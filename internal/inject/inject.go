package inject

type Key int

const (
	KeyEnter Key = iota + 1
	KeyEscape
	KeyTab
	KeyShiftTab
	KeyBackspace
	KeySpace
	KeyUndo
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
)

type Injector interface {
	Type(text string) error
	Clear() error
	PressEnter() error
	PressKey(k Key) error
	NewSession()
}
