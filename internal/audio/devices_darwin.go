//go:build darwin

package audio

/*
#cgo LDFLAGS: -framework CoreAudio -framework CoreFoundation

#include <CoreAudio/CoreAudio.h>
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>

static OSStatus genieDefaultInputDevice(AudioDeviceID *outID) {
	AudioObjectPropertyAddress addr = {
		kAudioHardwarePropertyDefaultInputDevice,
		kAudioObjectPropertyScopeGlobal,
		kAudioObjectPropertyElementMain
	};
	UInt32 size = sizeof(AudioDeviceID);
	return AudioObjectGetPropertyData(kAudioObjectSystemObject, &addr, 0, NULL, &size, outID);
}

static OSStatus genieListDevices(AudioDeviceID **outDevices, UInt32 *outCount) {
	AudioObjectPropertyAddress addr = {
		kAudioHardwarePropertyDevices,
		kAudioObjectPropertyScopeGlobal,
		kAudioObjectPropertyElementMain
	};
	UInt32 size = 0;
	OSStatus err = AudioObjectGetPropertyDataSize(kAudioObjectSystemObject, &addr, 0, NULL, &size);
	if (err != noErr || size == 0) {
		*outDevices = NULL;
		*outCount = 0;
		return err;
	}
	AudioDeviceID *ids = (AudioDeviceID *)malloc(size);
	if (ids == NULL) {
		*outDevices = NULL;
		*outCount = 0;
		return kAudioHardwareUnspecifiedError;
	}
	err = AudioObjectGetPropertyData(kAudioObjectSystemObject, &addr, 0, NULL, &size, ids);
	if (err != noErr) {
		free(ids);
		*outDevices = NULL;
		*outCount = 0;
		return err;
	}
	*outDevices = ids;
	*outCount = size / (UInt32)sizeof(AudioDeviceID);
	return noErr;
}

static UInt32 genieInputChannelCount(AudioDeviceID devID) {
	AudioObjectPropertyAddress addr = {
		kAudioDevicePropertyStreamConfiguration,
		kAudioDevicePropertyScopeInput,
		kAudioObjectPropertyElementMain
	};
	UInt32 size = 0;
	if (AudioObjectGetPropertyDataSize(devID, &addr, 0, NULL, &size) != noErr || size < sizeof(UInt32)) {
		return 0;
	}
	AudioBufferList *list = (AudioBufferList *)malloc(size);
	if (list == NULL) {
		return 0;
	}
	UInt32 channels = 0;
	if (AudioObjectGetPropertyData(devID, &addr, 0, NULL, &size, list) == noErr) {
		for (UInt32 i = 0; i < list->mNumberBuffers; i++) {
			channels += list->mBuffers[i].mNumberChannels;
		}
	}
	free(list);
	return channels;
}

static char *genieCopyDeviceString(AudioDeviceID devID, AudioObjectPropertySelector selector) {
	AudioObjectPropertyAddress addr = {
		selector,
		kAudioObjectPropertyScopeGlobal,
		kAudioObjectPropertyElementMain
	};
	CFStringRef cfStr = NULL;
	UInt32 size = sizeof(CFStringRef);
	if (AudioObjectGetPropertyData(devID, &addr, 0, NULL, &size, &cfStr) != noErr || cfStr == NULL) {
		return NULL;
	}
	CFIndex len = CFStringGetLength(cfStr);
	CFIndex maxSize = CFStringGetMaximumSizeForEncoding(len, kCFStringEncodingUTF8);
	if (maxSize < 0) {
		CFRelease(cfStr);
		return NULL;
	}
	size_t bufSize = (size_t)maxSize + 1;
	char *buf = (char *)malloc(bufSize);
	if (buf == NULL) {
		CFRelease(cfStr);
		return NULL;
	}
	if (!CFStringGetCString(cfStr, buf, (CFIndex)bufSize, kCFStringEncodingUTF8)) {
		free(buf);
		CFRelease(cfStr);
		return NULL;
	}
	CFRelease(cfStr);
	return buf;
}

static UInt32 genieDeviceTransportType(AudioDeviceID devID) {
	AudioObjectPropertyAddress addr = {
		kAudioDevicePropertyTransportType,
		kAudioObjectPropertyScopeGlobal,
		kAudioObjectPropertyElementMain
	};
	UInt32 transport = 0;
	UInt32 size = sizeof(UInt32);
	if (AudioObjectGetPropertyData(devID, &addr, 0, NULL, &size, &transport) != noErr) {
		return 0;
	}
	return transport;
}
*/
import "C"

import (
	"sort"
	"strings"
	"unsafe"
)

const (
	InputAuto          = ""
	InputSystemDefault = "system_default"
)

const (
	transportBluetoothA2DP      uint32 = 'b'<<24 | 'a'<<16 | '2'<<8 | 'd'
	transportContinuityMic      uint32 = 0x636D6963
	transportContinuityCapture  uint32 = 'c'<<24 | 'c'<<16 | 'a'<<8 | 'p'
	transportContinuityWired    uint32 = 'c'<<24 | 'c'<<16 | 'w'<<8 | 'd'
	transportContinuityWireless uint32 = 'c'<<24 | 'c'<<16 | 'w'<<8 | 'l'
	transportAutoAggregate      uint32 = 'f'<<24 | 'g'<<16 | 'r'<<8 | 'p'
	transportUnknownFourCC      uint32 = 'u'<<24 | 'n'<<16 | 'k'<<8 | 'n'
)

type DeviceInfo struct {
	UID         string `json:"uid"`
	Name        string `json:"name"`
	Transport   string `json:"transport"`
	IsDefault   bool   `json:"is_default"`
	IsBluetooth bool   `json:"is_bluetooth"`
	IsBuiltIn   bool   `json:"is_builtin"`
	IsVirtual   bool   `json:"is_virtual"`
}

type ResolvedInput struct {
	UID            string `json:"uid"`
	Name           string `json:"name"`
	Transport      string `json:"transport"`
	SkippedDefault string `json:"skipped_default,omitempty"`
}

func ListInputs() []DeviceInfo {
	var defaultID C.AudioDeviceID
	hasDefault := C.genieDefaultInputDevice(&defaultID) == C.noErr && defaultID != C.kAudioObjectUnknown

	var rawDevices *C.AudioDeviceID
	var count C.UInt32
	if C.genieListDevices(&rawDevices, &count) != C.noErr || rawDevices == nil || count == 0 {
		return []DeviceInfo{}
	}
	defer C.free(unsafe.Pointer(rawDevices))

	ids := unsafe.Slice(rawDevices, int(count))
	out := make([]DeviceInfo, 0, len(ids))
	for _, id := range ids {
		if C.genieInputChannelCount(id) == 0 {
			continue
		}
		uid := deviceString(id, C.kAudioDevicePropertyDeviceUID)
		if uid == "" {
			continue
		}
		name := deviceString(id, C.kAudioDevicePropertyDeviceNameCFString)
		if name == "" {
			name = uid
		}
		transport, isBT, isBuiltIn, isVirtual := classifyTransport(uint32(C.genieDeviceTransportType(id)), name)
		out = append(out, DeviceInfo{
			UID:         uid,
			Name:        name,
			Transport:   transport,
			IsDefault:   hasDefault && id == defaultID,
			IsBluetooth: isBT,
			IsBuiltIn:   isBuiltIn,
			IsVirtual:   isVirtual,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		gi, gj := sortGroup(out[i]), sortGroup(out[j])
		if gi != gj {
			return gi < gj
		}
		li, lj := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if li != lj {
			return li < lj
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].UID < out[j].UID
	})
	return out
}

func ResolveInput(preference string) ResolvedInput {
	inputs := ListInputs()
	var def *DeviceInfo
	for i := range inputs {
		if inputs[i].IsDefault {
			def = &inputs[i]
			break
		}
	}

	if preference == InputSystemDefault {
		if def == nil {
			return ResolvedInput{}
		}
		return resolvedFrom(*def, "")
	}

	if preference != "" {
		for _, d := range inputs {
			if d.UID == preference {
				return resolvedFrom(d, "")
			}
		}
	}

	if def != nil && !def.IsBluetooth {
		return resolvedFrom(*def, "")
	}

	if def != nil && def.IsBluetooth {
		skipped := def.Name
		for _, d := range inputs {
			if d.IsBuiltIn {
				return resolvedFrom(d, skipped)
			}
		}
		for _, d := range inputs {
			if !d.IsBluetooth && !d.IsVirtual && d.Transport != "continuity" {
				return resolvedFrom(d, skipped)
			}
		}
		for _, d := range inputs {
			if !d.IsBluetooth && !d.IsVirtual {
				return resolvedFrom(d, skipped)
			}
		}
		return resolvedFrom(*def, "")
	}

	for _, d := range inputs {
		if d.IsBuiltIn {
			return resolvedFrom(d, "")
		}
	}
	if len(inputs) > 0 {
		return resolvedFrom(inputs[0], "")
	}
	return ResolvedInput{}
}

func deviceString(id C.AudioDeviceID, selector C.AudioObjectPropertySelector) string {
	cs := C.genieCopyDeviceString(id, selector)
	if cs == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(cs))
	return C.GoString(cs)
}

func classifyTransport(raw uint32, name string) (transport string, isBT, isBuiltIn, isVirtual bool) {
	switch raw {
	case uint32(C.kAudioDeviceTransportTypeBuiltIn):
		return "built-in", false, true, false
	case uint32(C.kAudioDeviceTransportTypeBluetooth),
		uint32(C.kAudioDeviceTransportTypeBluetoothLE),
		transportBluetoothA2DP:
		return "bluetooth", true, false, false
	case uint32(C.kAudioDeviceTransportTypeUSB):
		return "usb", false, false, false
	case uint32(C.kAudioDeviceTransportTypeThunderbolt):
		return "thunderbolt", false, false, false
	case uint32(C.kAudioDeviceTransportTypeDisplayPort),
		uint32(C.kAudioDeviceTransportTypeHDMI):
		return "display", false, false, false
	case uint32(C.kAudioDeviceTransportTypeAggregate),
		transportAutoAggregate:
		return "aggregate", false, false, false
	case uint32(C.kAudioDeviceTransportTypeVirtual):
		return "virtual", false, false, true
	case transportContinuityMic,
		transportContinuityCapture,
		transportContinuityWired,
		transportContinuityWireless:
		return "continuity", false, false, false
	case 0, transportUnknownFourCC:
		if strings.Contains(name, "iPhone") || strings.Contains(name, "iPad") {
			return "continuity", false, false, false
		}
		return "other", false, false, false
	default:
		return "other", false, false, false
	}
}

func sortGroup(d DeviceInfo) int {
	switch {
	case d.IsBuiltIn:
		return 0
	case d.IsBluetooth:
		return 2
	case d.Transport == "continuity":
		return 3
	case d.IsVirtual:
		return 4
	default:
		return 1
	}
}

func resolvedFrom(d DeviceInfo, skipped string) ResolvedInput {
	return ResolvedInput{
		UID:            d.UID,
		Name:           d.Name,
		Transport:      d.Transport,
		SkippedDefault: skipped,
	}
}

func freeCBytes(ptr unsafe.Pointer) {
	if ptr != nil {
		C.free(ptr)
	}
}
