package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"genie/internal/audio"
	"genie/internal/clean"
	"genie/internal/config"
	"genie/internal/hotkey"
	"genie/internal/inject"
	"genie/internal/launchatlogin"
	"genie/internal/modeldownload"
	"genie/internal/permissions"
	"genie/internal/pipeline"
	"genie/internal/transcribe"
	"genie/internal/tray"
)

type App struct {
	ctx context.Context

	mu           sync.Mutex
	store        *config.Store
	whisper      *transcribe.Whisper
	pipeline     *pipeline.Pipeline
	modelLoading bool

	tray     tray.Tray
	hk       hotkey.Toggler
	dl       *modeldownload.Manager
	recorder *audio.Recorder
	injector inject.Injector
	remote   net.Listener
}

type AudioInputState struct {
	Devices  []audio.DeviceInfo  `json:"devices"`
	Resolved audio.ResolvedInput `json:"resolved"`
}

func NewApp() (*App, error) {
	store, err := config.NewStore()
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return &App{
		store:    store,
		dl:       modeldownload.NewManager(),
		injector: inject.New(),
	}, nil
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx

	cfg := a.store.Get()

	a.tray = tray.New()
	go a.handleTrayEvents()

	a.hk = hotkey.New(allBindingsFromConfig(cfg))
	a.syncHotkeyEnabled()
	if !a.hk.Active() {
		log.Printf("global triggers inactive (Accessibility permission?)")
	}
	go a.handleHotkey()

	rec, err := audio.NewRecorder()
	if err != nil {
		log.Printf("audio recorder init failed: %v", err)
	} else {
		rec.SetPreferredDevice(cfg.InputDevice)
		a.recorder = rec
	}

	if ln, err := listenRemote(); err != nil {
		log.Printf("remote audio socket: %v", err)
	} else {
		a.remote = ln
		go a.handleRemote(ln)
	}

	go a.loadWhisperAsync()
}

func listenRemote() (net.Listener, error) {
	dir, err := config.AppSupportDir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "remote.sock")
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}

func (a *App) handleRemote(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			log.Printf("remote audio accept: %v", err)
			return
		}
		a.mu.Lock()
		p := a.pipeline
		a.mu.Unlock()

		if p == nil {
			log.Printf("remote audio rejected: model not loaded")
			_ = conn.Close()
			continue
		}
		unix := conn.(*net.UnixConn)
		start := func() error { return p.StartFrom(audio.NewStream(unix), inject.NewRemote(unix)) }
		err = start()
		if errors.Is(err, pipeline.ErrRecording) {
			p.Stop()
			err = start()
		}
		if err != nil {
			log.Printf("remote audio rejected: %v", err)
			_ = conn.Close()
		}
	}
}

func (a *App) beforeClose(_ context.Context) bool {
	a.CancelTriggerCapture()
	return false
}

func (a *App) shutdown(_ context.Context) {
	if a.remote != nil {
		_ = a.remote.Close()
	}

	a.mu.Lock()
	p := a.pipeline
	w := a.whisper
	a.pipeline = nil
	a.whisper = nil
	a.mu.Unlock()

	if p != nil {
		p.Stop()
	}
	if a.hk != nil {
		a.hk.Close()
	}
	if a.tray != nil {
		a.tray.Close()
	}
	if w != nil {
		_ = w.Close()
	}
	if a.recorder != nil {
		a.recorder.Close()
	}
}

func (a *App) loadWhisperAsync() {
	a.mu.Lock()
	a.modelLoading = true
	a.mu.Unlock()
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "model_loading", true)
	}

	err := a.tryLoadWhisper()

	a.mu.Lock()
	a.modelLoading = false
	a.mu.Unlock()
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "model_loading", false)
	}
	if err != nil {
		log.Printf("whisper not loaded yet: %v", err)
		return
	}
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "model_loaded", a.store.Get().ModelName)
	}
}

func (a *App) tryLoadWhisper() error {
	cfg := a.store.Get()
	if !modeldownload.IsLocal(cfg.ModelName) {
		return fmt.Errorf("model %s not downloaded", cfg.ModelName)
	}
	if a.recorder == nil {
		return fmt.Errorf("audio recorder unavailable")
	}
	path, err := modeldownload.LocalPath(cfg.ModelName)
	if err != nil {
		return err
	}
	w, err := transcribe.New(path, cfg.Language)
	if err != nil {
		return err
	}
	w.SetInitialPrompt(clean.BuildWhisperPrompt(cfg.CodingMode, cfg.MagicWord, cfg.ClearWord, cfg.CustomVocab))

	p := pipeline.New(a.store, w, a.injector, a.recorder)
	p.OnState(a.onPipelineState)
	p.OnError(func(err error) {
		runtime.EventsEmit(a.ctx, "error", err.Error())
	})

	a.mu.Lock()
	oldPipeline := a.pipeline
	oldWhisper := a.whisper
	a.whisper = w
	a.pipeline = p
	a.mu.Unlock()

	if oldPipeline != nil {
		oldPipeline.Stop()
	}
	if oldWhisper != nil {
		_ = oldWhisper.Close()
	}

	go w.Warmup()
	return nil
}

func (a *App) onPipelineState(recording bool) {
	a.syncHotkeyEnabled()
	if a.tray != nil {
		a.tray.SetRecording(recording)
	}
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "recording_state", recording)
	}
}

func (a *App) syncHotkeyEnabled() {
	if a.hk == nil {
		return
	}
	a.mu.Lock()
	p := a.pipeline
	a.mu.Unlock()

	recording := p != nil && p.Recording()
	a.hk.SetEnabled(a.store.Get().HotkeyEnabled || recording)
}

func (a *App) handleTrayEvents() {
	for {
		select {
		case <-a.tray.Toggles():
			a.toggleRecording()
		case <-a.tray.SettingsOpens():
			a.showSettings()
		case <-a.tray.Quits():
			runtime.Quit(a.ctx)
		}
	}
}

func (a *App) handleHotkey() {
	for {
		select {
		case <-a.hk.Events():
			a.mu.Lock()
			p := a.pipeline
			a.mu.Unlock()

			if p != nil && p.Recording() {
				a.toggleRecording()
				continue
			}
			if !a.store.Get().HotkeyEnabled {
				continue
			}
			a.toggleRecording()

		case <-a.hk.Submits():
			if !a.store.Get().HotkeyEnabled {
				continue
			}
			a.handleSubmit()
		}
	}
}

func (a *App) handleSubmit() {
	a.mu.Lock()
	p := a.pipeline
	a.mu.Unlock()

	if p != nil && p.Recording() {
		p.Stop()
		time.Sleep(40 * time.Millisecond)
	}
	if err := a.injector.PressEnter(); err != nil {
		log.Printf("press enter: %v", err)
		if a.ctx != nil {
			runtime.EventsEmit(a.ctx, "error", err.Error())
		}
	}
}

func (a *App) toggleRecording() {
	a.mu.Lock()
	p := a.pipeline
	loading := a.modelLoading
	a.mu.Unlock()

	if p == nil {
		if loading {
			runtime.EventsEmit(a.ctx, "error", "Model is still loading — try again in a moment.")
			return
		}
		runtime.EventsEmit(a.ctx, "error", "Model not loaded — open Settings and download a model first.")
		a.showSettings()
		return
	}
	p.Toggle()
}

func (a *App) showSettings() {
	runtime.WindowUnminimise(a.ctx)
	runtime.WindowShow(a.ctx)
	runtime.WindowSetAlwaysOnTop(a.ctx, true)
	runtime.WindowSetAlwaysOnTop(a.ctx, false)
}

func (a *App) GetConfig() config.Config { return a.store.Get() }

func (a *App) SetConfig(in config.Config) (config.Config, error) {
	prev := a.store.Get()
	err := a.store.Update(func(c *config.Config) {
		c.ModelName = in.ModelName
		c.MagicWord = in.MagicWord
		c.ClearWord = in.ClearWord
		c.CodingMode = in.CodingMode
		c.CleanFillers = in.CleanFillers
		c.VoiceKeys = in.VoiceKeys
		c.CustomVocab = in.CustomVocab
		c.HotkeyEnabled = in.HotkeyEnabled
		c.Language = in.Language
		c.InputDevice = in.InputDevice
	})
	if err != nil {
		return config.Config{}, err
	}

	if a.recorder != nil {
		a.recorder.SetPreferredDevice(in.InputDevice)
	}
	a.syncHotkeyEnabled()

	a.mu.Lock()
	w := a.whisper
	a.mu.Unlock()

	if w != nil {
		w.SetLanguage(in.Language)
		w.SetInitialPrompt(clean.BuildWhisperPrompt(in.CodingMode, in.MagicWord, in.ClearWord, in.CustomVocab))
	}
	if in.ModelName != prev.ModelName && modeldownload.IsLocal(in.ModelName) {
		go a.loadWhisperAsync()
	}

	return a.store.Get(), nil
}

func (a *App) StartTriggerCapture(target string) error {
	if a.hk == nil {
		return fmt.Errorf("trigger listener unavailable")
	}
	if target != "submit" {
		target = "toggle"
	}
	ch, err := a.hk.StartCapture()
	if err != nil {
		return err
	}
	go func() {
		b, ok := <-ch
		if !ok {
			if a.ctx != nil {
				runtime.EventsEmit(a.ctx, "trigger_capture_cancelled")
			}
			return
		}
		trig := triggerFromBinding(b)
		var updated config.Config
		err := a.store.Update(func(c *config.Config) {
			c.Triggers = removeMatchingTrigger(c.Triggers, trig)
			c.SubmitTriggers = removeMatchingTrigger(c.SubmitTriggers, trig)
			if target == "submit" {
				c.SubmitTriggers = append(c.SubmitTriggers, trig)
			} else {
				c.Triggers = append(c.Triggers, trig)
			}
			updated = *c
			updated.Triggers = append([]config.Trigger{}, c.Triggers...)
			updated.SubmitTriggers = append([]config.Trigger{}, c.SubmitTriggers...)
		})
		if err != nil {
			if a.ctx != nil {
				runtime.EventsEmit(a.ctx, "error", err.Error())
			}
			return
		}
		if err := a.hk.SetBindings(allBindingsFromConfig(updated)); err != nil {
			log.Printf("set bindings: %v", err)
		}
		if a.ctx != nil {
			runtime.EventsEmit(a.ctx, "config_changed", updated)
			runtime.EventsEmit(a.ctx, "trigger_captured", trig)
		}
	}()
	return nil
}

func (a *App) CancelTriggerCapture() {
	if a.hk != nil {
		a.hk.CancelCapture()
	}
}

func (a *App) RemoveTrigger(target string, index int) (config.Config, error) {
	var updated config.Config
	err := a.store.Update(func(c *config.Config) {
		if target == "submit" {
			if index >= 0 && index < len(c.SubmitTriggers) {
				c.SubmitTriggers = append(c.SubmitTriggers[:index], c.SubmitTriggers[index+1:]...)
			}
		} else {
			if index >= 0 && index < len(c.Triggers) {
				c.Triggers = append(c.Triggers[:index], c.Triggers[index+1:]...)
			}
		}
		updated = *c
		updated.Triggers = append([]config.Trigger{}, c.Triggers...)
		updated.SubmitTriggers = append([]config.Trigger{}, c.SubmitTriggers...)
	})
	if err != nil {
		return config.Config{}, err
	}
	if a.hk != nil {
		if err := a.hk.SetBindings(allBindingsFromConfig(updated)); err != nil {
			return updated, err
		}
	}
	return updated, nil
}

func (a *App) GetAudioInputs() AudioInputState {
	pref := a.store.Get().InputDevice
	return AudioInputState{
		Devices:  audio.ListInputs(),
		Resolved: audio.ResolveInput(pref),
	}
}

func (a *App) GetPermissions() permissions.Status {
	st := permissions.Check()
	if st.Accessibility && a.hk != nil && !a.hk.Active() {
		if err := a.hk.EnsureStarted(); err != nil {
			log.Printf("start trigger tap after accessibility grant: %v", err)
		}
	}
	return st
}

func (a *App) RequestMicrophone()      { permissions.RequestMicrophone() }
func (a *App) PromptAccessibility()    { permissions.PromptAccessibility() }
func (a *App) OpenAccessibilityPrefs() { permissions.OpenAccessibilityPrefs() }

func (a *App) ResetAccessibility() error {
	if err := permissions.ResetAccessibility(); err != nil {
		runtime.EventsEmit(a.ctx, "error", err.Error())
		return err
	}
	return nil
}

func (a *App) OpenMicrophonePrefs() { permissions.OpenMicrophonePrefs() }

func (a *App) GetLaunchAtLogin() launchatlogin.State { return launchatlogin.Get() }

func (a *App) SetLaunchAtLogin(enable bool) (launchatlogin.State, error) {
	if err := launchatlogin.Set(enable); err != nil {
		return launchatlogin.Get(), err
	}
	return launchatlogin.Get(), nil
}

func (a *App) ListModels() []ModelEntry {
	out := make([]ModelEntry, 0, len(modeldownload.Catalog))
	for _, m := range modeldownload.Catalog {
		out = append(out, ModelEntry{
			ModelInfo:  m,
			Downloaded: modeldownload.IsLocal(m.Filename),
		})
	}
	return out
}

type ModelEntry struct {
	modeldownload.ModelInfo
	Downloaded bool `json:"downloaded"`
}

func (a *App) DownloadModel(filename string) error {
	go func() {
		err := a.dl.Download(filename)
		if err != nil {
			log.Printf("download %s: %v", filename, err)
		}
		runtime.EventsEmit(a.ctx, "model_progress", a.dl.Progress())
		if err == nil {
			a.loadWhisperAsync()
		}
	}()
	return nil
}

func (a *App) ModelProgress() modeldownload.Progress { return a.dl.Progress() }
func (a *App) CancelDownload()                       { a.dl.Cancel() }
func (a *App) ToggleRecording()                      { a.toggleRecording() }

func (a *App) IsRecording() bool {
	a.mu.Lock()
	p := a.pipeline
	a.mu.Unlock()
	if p == nil {
		return false
	}
	return p.Recording()
}

func (a *App) IsModelReady() bool {
	a.mu.Lock()
	ready := a.pipeline != nil
	a.mu.Unlock()
	return ready
}

func (a *App) IsModelLoading() bool {
	a.mu.Lock()
	loading := a.modelLoading
	a.mu.Unlock()
	return loading
}

func (a *App) HideWindow() {
	a.CancelTriggerCapture()
	runtime.WindowHide(a.ctx)
}

func (a *App) QuitApp() {
	a.shutdown(a.ctx)
	os.Exit(0)
}

func allBindingsFromConfig(cfg config.Config) []hotkey.Binding {
	out := make([]hotkey.Binding, 0, len(cfg.Triggers)+len(cfg.SubmitTriggers))
	out = append(out, bindingsFromTriggers(cfg.Triggers, hotkey.ActionToggle)...)
	out = append(out, bindingsFromTriggers(cfg.SubmitTriggers, hotkey.ActionSubmit)...)
	return out
}

func bindingsFromTriggers(triggers []config.Trigger, action hotkey.Action) []hotkey.Binding {
	out := make([]hotkey.Binding, 0, len(triggers))
	for _, t := range triggers {
		kind := hotkey.Kind(t.Kind)
		if kind == "" {
			kind = hotkey.KindKey
		}
		out = append(out, hotkey.Binding{
			Action: action,
			Kind:   kind,
			Code:   t.Code,
			Button: t.Button,
			Cmd:    t.Cmd,
			Ctrl:   t.Ctrl,
			Shift:  t.Shift,
			Alt:    t.Alt,
		})
	}
	return out
}

func removeMatchingTrigger(list []config.Trigger, target config.Trigger) []config.Trigger {
	out := list[:0]
	for _, item := range list {
		if !item.Equal(target) {
			out = append(out, item)
		}
	}
	return out
}

func triggerFromBinding(b hotkey.Binding) config.Trigger {
	return config.Trigger{
		Kind:   config.TriggerKind(b.Kind),
		Code:   b.Code,
		Button: b.Button,
		Cmd:    b.Cmd,
		Ctrl:   b.Ctrl,
		Shift:  b.Shift,
		Alt:    b.Alt,
		Label:  hotkey.FormatBindingLabel(b),
	}
}
