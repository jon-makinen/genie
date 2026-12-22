package keycode

import (
	"fmt"
	"strings"
	"unicode"
)

type KeyInfo struct {
	Code  uint16 `json:"code"`
	Label string `json:"label"`
}

var byEventCode = map[string]KeyInfo{
	"KeyA": {0x00, "A"}, "KeyB": {0x0B, "B"}, "KeyC": {0x08, "C"},
	"KeyD": {0x02, "D"}, "KeyE": {0x0E, "E"}, "KeyF": {0x03, "F"},
	"KeyG": {0x05, "G"}, "KeyH": {0x04, "H"}, "KeyI": {0x22, "I"},
	"KeyJ": {0x26, "J"}, "KeyK": {0x28, "K"}, "KeyL": {0x25, "L"},
	"KeyM": {0x2E, "M"}, "KeyN": {0x2D, "N"}, "KeyO": {0x1F, "O"},
	"KeyP": {0x23, "P"}, "KeyQ": {0x0C, "Q"}, "KeyR": {0x0F, "R"},
	"KeyS": {0x01, "S"}, "KeyT": {0x11, "T"}, "KeyU": {0x20, "U"},
	"KeyV": {0x09, "V"}, "KeyW": {0x0D, "W"}, "KeyX": {0x07, "X"},
	"KeyY": {0x10, "Y"}, "KeyZ": {0x06, "Z"},

	"Digit0": {0x1D, "0"}, "Digit1": {0x12, "1"}, "Digit2": {0x13, "2"},
	"Digit3": {0x14, "3"}, "Digit4": {0x15, "4"}, "Digit5": {0x17, "5"},
	"Digit6": {0x16, "6"}, "Digit7": {0x1A, "7"}, "Digit8": {0x1C, "8"},
	"Digit9": {0x19, "9"},

	"Space":       {0x31, "Space"},
	"Enter":       {0x24, "Return"},
	"NumpadEnter": {0x4C, "Num Enter"},
	"Tab":         {0x30, "Tab"},
	"Escape":      {0x35, "Esc"},
	"Backspace":   {0x33, "Delete"},
	"Delete":      {0x75, "Fwd Delete"},

	"ArrowUp":    {0x7E, "↑"},
	"ArrowDown":  {0x7D, "↓"},
	"ArrowLeft":  {0x7B, "←"},
	"ArrowRight": {0x7C, "→"},

	"F1": {0x7A, "F1"}, "F2": {0x78, "F2"}, "F3": {0x63, "F3"},
	"F4": {0x76, "F4"}, "F5": {0x60, "F5"}, "F6": {0x61, "F6"},
	"F7": {0x62, "F7"}, "F8": {0x64, "F8"}, "F9": {0x65, "F9"},
	"F10": {0x6D, "F10"}, "F11": {0x67, "F11"}, "F12": {0x6F, "F12"},
	"F13": {0x69, "F13"}, "F14": {0x6B, "F14"}, "F15": {0x71, "F15"},
	"F16": {0x6A, "F16"}, "F17": {0x40, "F17"}, "F18": {0x4F, "F18"},
	"F19": {0x50, "F19"}, "F20": {0x5A, "F20"},

	"Minus":         {0x1B, "-"},
	"Equal":         {0x18, "="},
	"BracketLeft":   {0x21, "["},
	"BracketRight":  {0x1E, "]"},
	"Backslash":     {0x2A, "\\"},
	"Semicolon":     {0x29, ";"},
	"Quote":         {0x27, "'"},
	"Comma":         {0x2B, ","},
	"Period":        {0x2F, "."},
	"Slash":         {0x2C, "/"},
	"Backquote":     {0x32, "`"},
	"IntlBackslash": {0x0A, "§"},

	"Home":     {0x73, "Home"},
	"End":      {0x77, "End"},
	"PageUp":   {0x74, "PgUp"},
	"PageDown": {0x79, "PgDn"},

	"Numpad0":        {0x52, "Num 0"},
	"Numpad1":        {0x53, "Num 1"},
	"Numpad2":        {0x54, "Num 2"},
	"Numpad3":        {0x55, "Num 3"},
	"Numpad4":        {0x56, "Num 4"},
	"Numpad5":        {0x57, "Num 5"},
	"Numpad6":        {0x58, "Num 6"},
	"Numpad7":        {0x59, "Num 7"},
	"Numpad8":        {0x5B, "Num 8"},
	"Numpad9":        {0x5C, "Num 9"},
	"NumpadDecimal":  {0x41, "Num ."},
	"NumpadMultiply": {0x43, "Num *"},
	"NumpadAdd":      {0x45, "Num +"},
	"NumpadDivide":   {0x4B, "Num /"},
	"NumpadSubtract": {0x4E, "Num -"},
	"NumpadEqual":    {0x51, "Num ="},
}

var modifierKeyLabels = map[uint16]string{
	0x37: "Left ⌘",
	0x36: "Right ⌘",
	0x3A: "Left ⌥",
	0x3D: "Right ⌥",
	0x3B: "Left ⌃",
	0x3E: "Right ⌃",
	0x38: "Left ⇧",
	0x3C: "Right ⇧",
	0x3F: "Fn",
	0x39: "Caps Lock",
}

var specialKeyLabels = map[uint16]string{
	0x0A: "§",

	0x31: "Space",
	0x24: "Return",
	0x30: "Tab",
	0x35: "Esc",
	0x33: "Delete",
	0x75: "Fwd Delete",

	0x7E: "↑",
	0x7D: "↓",
	0x7B: "←",
	0x7C: "→",

	0x73: "Home",
	0x77: "End",
	0x74: "PgUp",
	0x79: "PgDn",
	0x72: "Help",

	0x7A: "F1", 0x78: "F2", 0x63: "F3", 0x76: "F4", 0x60: "F5",
	0x61: "F6", 0x62: "F7", 0x64: "F8", 0x65: "F9", 0x6D: "F10",
	0x67: "F11", 0x6F: "F12", 0x69: "F13", 0x6B: "F14", 0x71: "F15",
	0x6A: "F16", 0x40: "F17", 0x4F: "F18", 0x50: "F19", 0x5A: "F20",

	0x52: "Num 0", 0x53: "Num 1", 0x54: "Num 2", 0x55: "Num 3", 0x56: "Num 4",
	0x57: "Num 5", 0x58: "Num 6", 0x59: "Num 7", 0x5B: "Num 8", 0x5C: "Num 9",
	0x41: "Num .", 0x43: "Num *", 0x45: "Num +", 0x47: "Num Clear",
	0x4B: "Num /", 0x4C: "Num Enter", 0x4E: "Num -", 0x51: "Num =",

	0x48: "Volume Up",
	0x49: "Volume Down",
	0x4A: "Mute",
	0x6E: "Menu",
	0x5D: "¥",
	0x5E: "_",
	0x5F: "Num ,",
	0x66: "Eisu",
	0x68: "Kana",
}

func FromEventCode(code string) (KeyInfo, bool) {
	info, ok := byEventCode[code]
	return info, ok
}

func FromMacCode(macCode uint16) (KeyInfo, bool) {
	for _, info := range byEventCode {
		if info.Code == macCode {
			return info, true
		}
	}
	return KeyInfo{}, false
}

func ModifierLabel(macCode uint16) string {
	if label, ok := modifierKeyLabels[macCode]; ok {
		return label
	}
	return fmt.Sprintf("Modifier 0x%02X", macCode)
}

func MouseButtonLabel(button int) string {
	switch button {
	case 0:
		return "Left Click"
	case 1:
		return "Right Click"
	case 2:
		return "Middle Click"
	default:
		return fmt.Sprintf("Mouse %d", button+1)
	}
}

func KeyLabel(macCode uint16) string {
	if label, ok := specialKeyLabels[macCode]; ok {
		return label
	}
	if label, ok := modifierKeyLabels[macCode]; ok {
		return label
	}
	if s := translateKeyCode(macCode); isDisplayable(s) {
		return strings.ToUpper(s)
	}
	if info, ok := FromMacCode(macCode); ok {
		return info.Label
	}
	return fmt.Sprintf("Key 0x%02X", macCode)
}

func FormatLabel(kind string, code uint16, button int, cmd, ctrl, shift, alt bool) string {
	if kind == "modifier" {
		return ModifierLabel(code)
	}

	var b strings.Builder
	if ctrl {
		b.WriteString("⌃")
	}
	if alt {
		b.WriteString("⌥")
	}
	if shift {
		b.WriteString("⇧")
	}
	if cmd {
		b.WriteString("⌘")
	}

	if kind == "mouse" {
		b.WriteString(MouseButtonLabel(button))
	} else {
		b.WriteString(KeyLabel(code))
	}
	return b.String()
}

func isDisplayable(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) || unicode.IsSpace(r) {
			return false
		}
	}
	return true
}
