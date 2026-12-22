package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

type TriggerKind string

const (
	TriggerKey      TriggerKind = "key"
	TriggerMouse    TriggerKind = "mouse"
	TriggerModifier TriggerKind = "modifier"
)

type Trigger struct {
	Kind   TriggerKind `json:"kind"`
	Code   uint16      `json:"code,omitempty"`
	Button int         `json:"button,omitempty"`
	Cmd    bool        `json:"cmd,omitempty"`
	Ctrl   bool        `json:"ctrl,omitempty"`
	Shift  bool        `json:"shift,omitempty"`
	Alt    bool        `json:"alt,omitempty"`
	Label  string      `json:"label"`
}

func (t Trigger) Equal(other Trigger) bool {
	return t.Kind == other.Kind &&
		t.Code == other.Code &&
		t.Button == other.Button &&
		t.Cmd == other.Cmd &&
		t.Ctrl == other.Ctrl &&
		t.Shift == other.Shift &&
		t.Alt == other.Alt
}

type legacyHotkey struct {
	Code  uint16 `json:"code"`
	Cmd   bool   `json:"cmd"`
	Ctrl  bool   `json:"ctrl"`
	Shift bool   `json:"shift"`
	Alt   bool   `json:"alt"`
	Label string `json:"label"`
}

type Config struct {
	ModelName      string    `json:"model_name"`
	MagicWord      string    `json:"magic_word"`
	ClearWord      string    `json:"clear_word"`
	CodingMode     bool      `json:"coding_mode"`
	CleanFillers   bool      `json:"clean_fillers"`
	VoiceKeys      bool      `json:"voice_keys"`
	CustomVocab    string    `json:"custom_vocab"`
	HotkeyEnabled  bool      `json:"hotkey_enabled"`
	Triggers       []Trigger `json:"triggers"`
	SubmitTriggers []Trigger `json:"submit_triggers"`
	Language       string    `json:"language"`
	InputDevice    string    `json:"input_device"`
}

func defaults() Config {
	return Config{
		ModelName:     "ggml-large-v3-turbo-q5_0.bin",
		MagicWord:     "genie",
		ClearWord:     "delete",
		CodingMode:    true,
		CleanFillers:  true,
		VoiceKeys:     true,
		CustomVocab:   "",
		HotkeyEnabled: true,
		Triggers: []Trigger{
			{Kind: TriggerKey, Code: 0x0A, Label: "§"},
		},
		SubmitTriggers: []Trigger{},
		Language:       "auto",
		InputDevice:    "",
	}
}

type Store struct {
	path string
	mu   sync.RWMutex
	cfg  Config
}

func NewStore() (*Store, error) {
	dir, err := AppSupportDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create config dir: %w", err)
	}
	s := &Store{path: filepath.Join(dir, "config.json"), cfg: defaults()}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func AppSupportDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "Application Support", "Genie"), nil
}

func ModelsDir() (string, error) {
	base, err := AppSupportDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "models"), nil
}

func (s *Store) load() error {
	data, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return s.save()
	}
	if err != nil {
		return fmt.Errorf("read config: %w", err)
	}

	cfg := defaults()
	if err := json.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("parse config: %w", err)
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err == nil {
		if _, hasTriggers := raw["triggers"]; !hasTriggers {
			if legacyRaw, hasLegacy := raw["hotkey"]; hasLegacy {
				var hk legacyHotkey
				if err := json.Unmarshal(legacyRaw, &hk); err == nil && hk.Code != 0 {
					cfg.Triggers = []Trigger{{
						Kind:  TriggerKey,
						Code:  hk.Code,
						Cmd:   hk.Cmd,
						Ctrl:  hk.Ctrl,
						Shift: hk.Shift,
						Alt:   hk.Alt,
						Label: hk.Label,
					}}
				}
			}
		}
	}

	if cfg.Triggers == nil {
		cfg.Triggers = []Trigger{}
	}
	for i := range cfg.Triggers {
		if cfg.Triggers[i].Kind == "" {
			cfg.Triggers[i].Kind = TriggerKey
		}
	}
	if cfg.SubmitTriggers == nil {
		cfg.SubmitTriggers = []Trigger{}
	}
	for i := range cfg.SubmitTriggers {
		if cfg.SubmitTriggers[i].Kind == "" {
			cfg.SubmitTriggers[i].Kind = TriggerKey
		}
	}

	s.cfg = cfg
	return nil
}

func (s *Store) save() error {
	if s.cfg.Triggers == nil {
		s.cfg.Triggers = []Trigger{}
	}
	if s.cfg.SubmitTriggers == nil {
		s.cfg.SubmitTriggers = []Trigger{}
	}
	data, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, data, 0o644)
}

func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := s.cfg
	out.Triggers = append([]Trigger{}, s.cfg.Triggers...)
	out.SubmitTriggers = append([]Trigger{}, s.cfg.SubmitTriggers...)
	return out
}

func (s *Store) Update(fn func(*Config)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.cfg)
	if s.cfg.Triggers == nil {
		s.cfg.Triggers = []Trigger{}
	}
	if s.cfg.SubmitTriggers == nil {
		s.cfg.SubmitTriggers = []Trigger{}
	}
	return s.save()
}
