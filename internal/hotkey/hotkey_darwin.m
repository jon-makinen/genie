#import <CoreGraphics/CoreGraphics.h>
#import <CoreFoundation/CoreFoundation.h>
#include <pthread.h>
#include <stdint.h>
#include <string.h>
#include <time.h>

#include "_cgo_export.h"

#define GENIE_MAX_BINDINGS 64
#define GENIE_EVENT_TAG    0x47454E49LL
#define GENIE_TAP_MAX_NS   500000000ULL

#define GENIE_KIND_KEY      1
#define GENIE_KIND_MOUSE    2
#define GENIE_KIND_MODIFIER 3

#define GENIE_MOD_CMD   (1u << 0)
#define GENIE_MOD_CTRL  (1u << 1)
#define GENIE_MOD_SHIFT (1u << 2)
#define GENIE_MOD_ALT   (1u << 3)

#define GENIE_MOD_MASK (kCGEventFlagMaskCommand | kCGEventFlagMaskControl | kCGEventFlagMaskShift | kCGEventFlagMaskAlternate)
#define GENIE_ALL_MOD_MASK (GENIE_MOD_MASK | kCGEventFlagMaskSecondaryFn)

typedef struct {
    uint8_t      action;
    uint8_t      kind;
    uint16_t     code;
    int32_t      button;
    CGEventFlags modFlags;
} internal_binding_t;

static pthread_mutex_t gLock = PTHREAD_MUTEX_INITIALIZER;
static pthread_cond_t  gStartCond = PTHREAD_COND_INITIALIZER;

static pthread_t      gThread;
static int            gThreadRunning = 0;
static int            gStartDone = 0;
static int            gStartResult = 0;
static int            gActive = 0;
static CFMachPortRef  gTap = NULL;
static CFRunLoopRef   gRunLoop = NULL;

static internal_binding_t gBindings[GENIE_MAX_BINDINGS];
static int                gBindingCount = 0;
static int                gEnabled = 1;

static int      gCapturing = 0;
static uint64_t gCaptureGen = 0;

static uint64_t gSwallowedKeys[4] = {0, 0, 0, 0};
static uint64_t gSwallowedButtons = 0;

static int      gPendingModCode = -1;
static uint64_t gPendingModTime = 0;
static int      gPendingModDirty = 0;
static int      gLastAlphaShift = 0;

static CGEventFlags mods_to_flags(uint8_t mods) {
    CGEventFlags f = 0;
    if (mods & GENIE_MOD_CMD)   f |= kCGEventFlagMaskCommand;
    if (mods & GENIE_MOD_CTRL)  f |= kCGEventFlagMaskControl;
    if (mods & GENIE_MOD_SHIFT) f |= kCGEventFlagMaskShift;
    if (mods & GENIE_MOD_ALT)   f |= kCGEventFlagMaskAlternate;
    return f;
}

static uint8_t flags_to_mods(CGEventFlags f) {
    uint8_t m = 0;
    if (f & kCGEventFlagMaskCommand)   m |= GENIE_MOD_CMD;
    if (f & kCGEventFlagMaskControl)   m |= GENIE_MOD_CTRL;
    if (f & kCGEventFlagMaskShift)     m |= GENIE_MOD_SHIFT;
    if (f & kCGEventFlagMaskAlternate) m |= GENIE_MOD_ALT;
    return m;
}

static CGEventFlags modifier_flag_for_keycode(uint16_t code) {
    switch (code) {
        case 0x37:
        case 0x36:
            return kCGEventFlagMaskCommand;
        case 0x38:
        case 0x3C:
            return kCGEventFlagMaskShift;
        case 0x3A:
        case 0x3D:
            return kCGEventFlagMaskAlternate;
        case 0x3B:
        case 0x3E:
            return kCGEventFlagMaskControl;
        case 0x3F:
            return kCGEventFlagMaskSecondaryFn;
        case 0x39:
            return kCGEventFlagMaskAlphaShift;
        default:
            return 0;
    }
}

static inline int key_is_swallowed(uint16_t code) {
    if (code >= 256) return 0;
    return (gSwallowedKeys[code >> 6] & (1ULL << (code & 63))) != 0;
}

static inline void key_set_swallowed(uint16_t code) {
    if (code < 256) {
        gSwallowedKeys[code >> 6] |= (1ULL << (code & 63));
    }
}

static inline void key_clear_swallowed(uint16_t code) {
    if (code < 256) {
        gSwallowedKeys[code >> 6] &= ~(1ULL << (code & 63));
    }
}

static inline int button_is_swallowed(int64_t btn) {
    if (btn < 0 || btn >= 64) return 0;
    return (gSwallowedButtons & (1ULL << btn)) != 0;
}

static inline void button_set_swallowed(int64_t btn) {
    if (btn >= 0 && btn < 64) {
        gSwallowedButtons |= (1ULL << btn);
    }
}

static inline void button_clear_swallowed(int64_t btn) {
    if (btn >= 0 && btn < 64) {
        gSwallowedButtons &= ~(1ULL << btn);
    }
}

static int match_key_binding(uint16_t code, CGEventFlags maskedFlags, uint8_t *outAction) {
    for (int i = 0; i < gBindingCount; i++) {
        if (gBindings[i].kind == GENIE_KIND_KEY &&
            gBindings[i].code == code &&
            gBindings[i].modFlags == maskedFlags) {
            *outAction = gBindings[i].action;
            return 1;
        }
    }
    return 0;
}

static int match_mouse_binding(int32_t button, CGEventFlags maskedFlags, uint8_t *outAction) {
    for (int i = 0; i < gBindingCount; i++) {
        if (gBindings[i].kind == GENIE_KIND_MOUSE &&
            gBindings[i].button == button &&
            gBindings[i].modFlags == maskedFlags) {
            *outAction = gBindings[i].action;
            return 1;
        }
    }
    return 0;
}

static int match_modifier_binding(uint16_t code, uint8_t *outAction) {
    for (int i = 0; i < gBindingCount; i++) {
        if (gBindings[i].kind == GENIE_KIND_MODIFIER &&
            gBindings[i].code == code) {
            *outAction = gBindings[i].action;
            return 1;
        }
    }
    return 0;
}

static CGEventRef tap_callback(CGEventTapProxy proxy, CGEventType type, CGEventRef event, void *userInfo) {
    (void)proxy;
    (void)userInfo;

    if (type == kCGEventTapDisabledByTimeout || type == kCGEventTapDisabledByUserInput) {
        pthread_mutex_lock(&gLock);
        CFMachPortRef tap = gTap;
        pthread_mutex_unlock(&gLock);
        if (tap != NULL) {
            CGEventTapEnable(tap, true);
        }
        return event;
    }

    if (CGEventGetIntegerValueField(event, kCGEventSourceUserData) == GENIE_EVENT_TAG) {
        return event;
    }

    switch (type) {
        case kCGEventKeyUp: {
            uint16_t code = (uint16_t)CGEventGetIntegerValueField(event, kCGKeyboardEventKeycode);
            pthread_mutex_lock(&gLock);
            if (key_is_swallowed(code)) {
                key_clear_swallowed(code);
                pthread_mutex_unlock(&gLock);
                return NULL;
            }
            pthread_mutex_unlock(&gLock);
            return event;
        }

        case kCGEventOtherMouseUp: {
            int64_t btn = CGEventGetIntegerValueField(event, kCGMouseEventButtonNumber);
            pthread_mutex_lock(&gLock);
            if (button_is_swallowed(btn)) {
                button_clear_swallowed(btn);
                pthread_mutex_unlock(&gLock);
                return NULL;
            }
            pthread_mutex_unlock(&gLock);
            return event;
        }

        case kCGEventOtherMouseDragged: {
            int64_t btn = CGEventGetIntegerValueField(event, kCGMouseEventButtonNumber);
            pthread_mutex_lock(&gLock);
            if (button_is_swallowed(btn)) {
                pthread_mutex_unlock(&gLock);
                return NULL;
            }
            pthread_mutex_unlock(&gLock);
            return event;
        }

        case kCGEventKeyDown: {
            uint16_t code = (uint16_t)CGEventGetIntegerValueField(event, kCGKeyboardEventKeycode);
            int64_t autorepeat = CGEventGetIntegerValueField(event, kCGKeyboardEventAutorepeat);
            CGEventFlags masked = CGEventGetFlags(event) & GENIE_MOD_MASK;

            pthread_mutex_lock(&gLock);
            if (!gEnabled && !gCapturing) {
                pthread_mutex_unlock(&gLock);
                return event;
            }
            gPendingModDirty = 1;

            if (gCapturing) {
                if (autorepeat != 0) {
                    int sw = key_is_swallowed(code);
                    pthread_mutex_unlock(&gLock);
                    return sw ? NULL : event;
                }
                key_set_swallowed(code);
                uint64_t gen = gCaptureGen;
                gCapturing = 0;
                pthread_mutex_unlock(&gLock);

                if (code == 0x35 && masked == 0) {
                    genieHotkeyCaptureCancelled(gen);
                } else {
                    genieHotkeyCaptured(gen, GENIE_KIND_KEY, code, 0, flags_to_mods(masked));
                }
                return NULL;
            }

            uint8_t action = 0;
            if (match_key_binding(code, masked, &action)) {
                key_set_swallowed(code);
                pthread_mutex_unlock(&gLock);
                if (autorepeat == 0) {
                    genieHotkeyTriggered(action);
                }
                return NULL;
            }

            if (autorepeat != 0 && key_is_swallowed(code)) {
                pthread_mutex_unlock(&gLock);
                return NULL;
            }

            pthread_mutex_unlock(&gLock);
            return event;
        }

        case kCGEventOtherMouseDown: {
            int64_t btn = CGEventGetIntegerValueField(event, kCGMouseEventButtonNumber);
            CGEventFlags masked = CGEventGetFlags(event) & GENIE_MOD_MASK;

            pthread_mutex_lock(&gLock);
            if (!gEnabled && !gCapturing) {
                pthread_mutex_unlock(&gLock);
                return event;
            }
            gPendingModDirty = 1;

            if (btn < 2) {
                pthread_mutex_unlock(&gLock);
                return event;
            }

            if (gCapturing) {
                button_set_swallowed(btn);
                uint64_t gen = gCaptureGen;
                gCapturing = 0;
                pthread_mutex_unlock(&gLock);

                genieHotkeyCaptured(gen, GENIE_KIND_MOUSE, 0, (int32_t)btn, flags_to_mods(masked));
                return NULL;
            }

            uint8_t action = 0;
            if (match_mouse_binding((int32_t)btn, masked, &action)) {
                button_set_swallowed(btn);
                pthread_mutex_unlock(&gLock);
                genieHotkeyTriggered(action);
                return NULL;
            }

            pthread_mutex_unlock(&gLock);
            return event;
        }

        case kCGEventFlagsChanged: {
            uint16_t code = (uint16_t)CGEventGetIntegerValueField(event, kCGKeyboardEventKeycode);
            CGEventFlags rawFlags = CGEventGetFlags(event);
            CGEventFlags modBit = modifier_flag_for_keycode(code);

            pthread_mutex_lock(&gLock);
            int alphaOn = (rawFlags & kCGEventFlagMaskAlphaShift) != 0;
            int alphaToggled = (alphaOn != gLastAlphaShift);
            gLastAlphaShift = alphaOn;

            if (!gEnabled && !gCapturing) {
                gPendingModCode = -1;
                gPendingModDirty = 0;
                pthread_mutex_unlock(&gLock);
                return event;
            }

            if (modBit == 0) {
                pthread_mutex_unlock(&gLock);
                return event;
            }

            CGEventFlags otherMods = (rawFlags & GENIE_ALL_MOD_MASK) & ~modBit;

            if (code == 0x39) {
                if (gPendingModCode >= 0 || otherMods != 0) {
                    gPendingModDirty = 1;
                    pthread_mutex_unlock(&gLock);
                    return event;
                }
                if (alphaToggled) {
                    if (gCapturing) {
                        uint64_t gen = gCaptureGen;
                        gCapturing = 0;
                        pthread_mutex_unlock(&gLock);
                        genieHotkeyCaptured(gen, GENIE_KIND_MODIFIER, code, 0, 0);
                        return event;
                    }
                    uint8_t action = 0;
                    if (gEnabled && match_modifier_binding(code, &action)) {
                        pthread_mutex_unlock(&gLock);
                        genieHotkeyTriggered(action);
                        return event;
                    }
                }
                pthread_mutex_unlock(&gLock);
                return event;
            }

            int isDown = (rawFlags & modBit) != 0;
            if (isDown) {
                if (gPendingModCode == -1 && otherMods == 0) {
                    gPendingModCode = (int)code;
                    gPendingModTime = clock_gettime_nsec_np(CLOCK_UPTIME_RAW);
                    gPendingModDirty = 0;
                } else {
                    gPendingModDirty = 1;
                }
                pthread_mutex_unlock(&gLock);
                return event;
            }

            if (gPendingModCode == (int)code) {
                uint64_t now = clock_gettime_nsec_np(CLOCK_UPTIME_RAW);
                int clean = (!gPendingModDirty && otherMods == 0 &&
                             now >= gPendingModTime && (now - gPendingModTime) <= GENIE_TAP_MAX_NS);
                gPendingModCode = -1;
                gPendingModDirty = 0;
                if (clean) {
                    if (gCapturing) {
                        uint64_t gen = gCaptureGen;
                        gCapturing = 0;
                        pthread_mutex_unlock(&gLock);
                        genieHotkeyCaptured(gen, GENIE_KIND_MODIFIER, code, 0, 0);
                        return event;
                    }
                    uint8_t action = 0;
                    if (gEnabled && match_modifier_binding(code, &action)) {
                        pthread_mutex_unlock(&gLock);
                        genieHotkeyTriggered(action);
                        return event;
                    }
                }
                pthread_mutex_unlock(&gLock);
                return event;
            }

            gPendingModDirty = 1;
            if ((rawFlags & GENIE_ALL_MOD_MASK) == 0) {
                gPendingModCode = -1;
                gPendingModDirty = 0;
            }
            pthread_mutex_unlock(&gLock);
            return event;
        }

        default:
            return event;
    }
}

static void *tap_thread_main(void *arg) {
    (void)arg;

    CGEventMask mask =
        CGEventMaskBit(kCGEventKeyDown) |
        CGEventMaskBit(kCGEventKeyUp) |
        CGEventMaskBit(kCGEventFlagsChanged) |
        CGEventMaskBit(kCGEventOtherMouseDown) |
        CGEventMaskBit(kCGEventOtherMouseUp) |
        CGEventMaskBit(kCGEventOtherMouseDragged);

    CFMachPortRef tap = CGEventTapCreate(
        kCGSessionEventTap,
        kCGHeadInsertEventTap,
        kCGEventTapOptionDefault,
        mask,
        tap_callback,
        NULL
    );
    if (tap == NULL) {
        pthread_mutex_lock(&gLock);
        gStartResult = 0;
        gStartDone = 1;
        pthread_cond_signal(&gStartCond);
        pthread_mutex_unlock(&gLock);
        return NULL;
    }

    CFRunLoopSourceRef src = CFMachPortCreateRunLoopSource(kCFAllocatorDefault, tap, 0);
    if (src == NULL) {
        CFMachPortInvalidate(tap);
        CFRelease(tap);
        pthread_mutex_lock(&gLock);
        gStartResult = 0;
        gStartDone = 1;
        pthread_cond_signal(&gStartCond);
        pthread_mutex_unlock(&gLock);
        return NULL;
    }

    CFRunLoopRef rl = CFRunLoopGetCurrent();

    pthread_mutex_lock(&gLock);
    gTap = tap;
    gRunLoop = rl;
    memset(gSwallowedKeys, 0, sizeof(gSwallowedKeys));
    gSwallowedButtons = 0;
    gPendingModCode = -1;
    gPendingModDirty = 0;
    gLastAlphaShift = (CGEventSourceFlagsState(kCGEventSourceStateCombinedSessionState) & kCGEventFlagMaskAlphaShift) != 0;
    pthread_mutex_unlock(&gLock);

    CFRunLoopAddSource(rl, src, kCFRunLoopCommonModes);
    CGEventTapEnable(tap, true);

    // Signal startup from inside the running loop so CFRunLoopStop cannot race ahead of CFRunLoopRun.
    CFRunLoopPerformBlock(rl, kCFRunLoopDefaultMode, ^{
        pthread_mutex_lock(&gLock);
        gActive = 1;
        gStartResult = 1;
        gStartDone = 1;
        pthread_cond_signal(&gStartCond);
        pthread_mutex_unlock(&gLock);
    });
    CFRunLoopWakeUp(rl);

    CFRunLoopRun();

    pthread_mutex_lock(&gLock);
    gActive = 0;
    gTap = NULL;
    gRunLoop = NULL;
    gCapturing = 0;
    memset(gSwallowedKeys, 0, sizeof(gSwallowedKeys));
    gSwallowedButtons = 0;
    gPendingModCode = -1;
    gPendingModDirty = 0;
    pthread_mutex_unlock(&gLock);

    CGEventTapEnable(tap, false);
    CFRunLoopRemoveSource(rl, src, kCFRunLoopCommonModes);
    CFMachPortInvalidate(tap);
    CFRelease(src);
    CFRelease(tap);
    return NULL;
}

int genie_hotkey_start(void) {
    pthread_mutex_lock(&gLock);
    if (gActive) {
        pthread_mutex_unlock(&gLock);
        return 1;
    }
    int needJoin = gThreadRunning;
    pthread_mutex_unlock(&gLock);

    if (needJoin) {
        pthread_join(gThread, NULL);
        pthread_mutex_lock(&gLock);
        gThreadRunning = 0;
        pthread_mutex_unlock(&gLock);
    }

    pthread_mutex_lock(&gLock);
    gStartDone = 0;
    gStartResult = 0;
    pthread_mutex_unlock(&gLock);

    if (pthread_create(&gThread, NULL, tap_thread_main, NULL) != 0) {
        return 0;
    }

    pthread_mutex_lock(&gLock);
    while (!gStartDone) {
        pthread_cond_wait(&gStartCond, &gLock);
    }
    int ok = gStartResult;
    if (ok) {
        gThreadRunning = 1;
    }
    pthread_mutex_unlock(&gLock);

    if (!ok) {
        pthread_join(gThread, NULL);
    }
    return ok;
}

void genie_hotkey_stop(void) {
    pthread_mutex_lock(&gLock);
    int running = gThreadRunning;
    CFRunLoopRef rl = gRunLoop;
    pthread_mutex_unlock(&gLock);

    if (!running) {
        return;
    }
    if (rl != NULL) {
        CFRunLoopStop(rl);
        CFRunLoopWakeUp(rl);
    }
    pthread_join(gThread, NULL);

    pthread_mutex_lock(&gLock);
    gThreadRunning = 0;
    pthread_mutex_unlock(&gLock);
}

int genie_hotkey_active(void) {
    pthread_mutex_lock(&gLock);
    int active = gActive;
    pthread_mutex_unlock(&gLock);
    return active;
}

void genie_hotkey_set_enabled(int enabled) {
    pthread_mutex_lock(&gLock);
    gEnabled = enabled ? 1 : 0;
    gPendingModCode = -1;
    gPendingModDirty = 0;
    pthread_mutex_unlock(&gLock);
}

void genie_hotkey_set_bindings(const genie_binding_t *bindings, int count) {
    pthread_mutex_lock(&gLock);
    if (bindings == NULL || count <= 0) {
        gBindingCount = 0;
        pthread_mutex_unlock(&gLock);
        return;
    }
    if (count > GENIE_MAX_BINDINGS) {
        count = GENIE_MAX_BINDINGS;
    }
    for (int i = 0; i < count; i++) {
        gBindings[i].action = bindings[i].action;
        gBindings[i].kind = bindings[i].kind;
        gBindings[i].code = bindings[i].code;
        gBindings[i].button = bindings[i].button;
        gBindings[i].modFlags = mods_to_flags(bindings[i].mods);
    }
    gBindingCount = count;
    pthread_mutex_unlock(&gLock);
}

void genie_hotkey_start_capture(uint64_t gen) {
    pthread_mutex_lock(&gLock);
    gCaptureGen = gen;
    gCapturing = 1;
    gPendingModCode = -1;
    gPendingModDirty = 0;
    pthread_mutex_unlock(&gLock);
}

void genie_hotkey_cancel_capture(void) {
    pthread_mutex_lock(&gLock);
    gCapturing = 0;
    gPendingModCode = -1;
    gPendingModDirty = 0;
    pthread_mutex_unlock(&gLock);
}
