//go:build darwin

package keycode

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Carbon -framework Foundation

#import <Carbon/Carbon.h>
#import <Foundation/Foundation.h>
#import <dispatch/dispatch.h>
#include <stdlib.h>
#include <string.h>

static char* genie_translate_keycode(uint16_t keyCode) {
    __block char *result = NULL;
    void (^translate)(void) = ^{
        @autoreleasepool {
            TISInputSourceRef src = TISCopyCurrentKeyboardLayoutInputSource();
            if (src == NULL) {
                src = TISCopyCurrentASCIICapableKeyboardLayoutInputSource();
            }
            if (src == NULL) {
                return;
            }
            CFDataRef layoutData = (CFDataRef)TISGetInputSourceProperty(src, kTISPropertyUnicodeKeyLayoutData);
            if (layoutData == NULL) {
                CFRelease(src);
                src = TISCopyCurrentASCIICapableKeyboardLayoutInputSource();
                if (src == NULL) {
                    return;
                }
                layoutData = (CFDataRef)TISGetInputSourceProperty(src, kTISPropertyUnicodeKeyLayoutData);
            }
            if (layoutData != NULL) {
                const UCKeyboardLayout *layout = (const UCKeyboardLayout *)CFDataGetBytePtr(layoutData);
                UInt32 deadKeyState = 0;
                UniChar chars[8];
                UniCharCount actualLen = 0;
                OSStatus st = UCKeyTranslate(
                    layout,
                    (UInt16)keyCode,
                    kUCKeyActionDisplay,
                    0,
                    LMGetKbdType(),
                    kUCKeyTranslateNoDeadKeysMask,
                    &deadKeyState,
                    sizeof(chars) / sizeof(chars[0]),
                    &actualLen,
                    chars
                );
                if (st == noErr && actualLen == 0 && deadKeyState != 0) {
                    st = UCKeyTranslate(
                        layout,
                        kVK_Space,
                        kUCKeyActionDown,
                        0,
                        LMGetKbdType(),
                        kUCKeyTranslateNoDeadKeysMask,
                        &deadKeyState,
                        sizeof(chars) / sizeof(chars[0]),
                        &actualLen,
                        chars
                    );
                }
                if (st == noErr && actualLen > 0) {
                    NSString *s = [[NSString alloc] initWithCharacters:chars length:actualLen];
                    const char *utf8 = [s UTF8String];
                    if (utf8 != NULL) {
                        result = strdup(utf8);
                    }
                }
            }
            CFRelease(src);
        }
    };

    // TIS APIs assert main-thread execution on modern macOS.
    if ([NSThread isMainThread]) {
        translate();
    } else {
        dispatch_sync(dispatch_get_main_queue(), translate);
    }
    return result;
}
*/
import "C"

import "unsafe"

func translateKeyCode(macCode uint16) string {
	cstr := C.genie_translate_keycode(C.uint16_t(macCode))
	if cstr == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(cstr))
	return C.GoString(cstr)
}
