<script lang="ts">
  import { onMount, onDestroy } from "svelte";
  import {
    GetConfig,
    SetConfig,
    StartTriggerCapture,
    CancelTriggerCapture,
    RemoveTrigger,
    GetAudioInputs,
    GetPermissions,
    RequestMicrophone,
    PromptAccessibility,
    OpenAccessibilityPrefs,
    OpenMicrophonePrefs,
    ResetAccessibility,
    GetLaunchAtLogin,
    SetLaunchAtLogin,
    ListModels,
    DownloadModel,
    ModelProgress,
    CancelDownload,
    ToggleRecording,
    IsRecording,
    IsModelReady,
    IsModelLoading,
    HideWindow,
    QuitApp,
  } from "../wailsjs/go/main/App.js";
  import { EventsOn, EventsOff } from "../wailsjs/runtime/runtime.js";

  type ModelEntry = {
    filename: string;
    url: string;
    label: string;
    downloaded: boolean;
  };

  type Progress = {
    filename: string;
    downloaded: number;
    total: number;
    done: boolean;
    error?: string;
  };

  type Trigger = {
    kind: string;
    code?: number;
    button?: number;
    cmd?: boolean;
    ctrl?: boolean;
    shift?: boolean;
    alt?: boolean;
    label: string;
  };

  type Config = {
    model_name: string;
    magic_word: string;
    clear_word: string;
    coding_mode: boolean;
    clean_fillers: boolean;
    voice_keys: boolean;
    custom_vocab: string;
    hotkey_enabled: boolean;
    triggers: Trigger[];
    submit_triggers: Trigger[];
    language: string;
    input_device: string;
  };

  type AudioDevice = {
    uid: string;
    name: string;
    transport: string;
    is_default: boolean;
    is_bluetooth: boolean;
    is_builtin: boolean;
    is_virtual: boolean;
  };

  type ResolvedInput = {
    uid: string;
    name: string;
    transport: string;
    skipped_default?: string;
  };

  type AudioInputState = {
    devices: AudioDevice[];
    resolved: ResolvedInput;
  };

  type Permissions = { microphone: boolean; accessibility: boolean };

  type LaunchAtLogin = {
    enabled: boolean;
    supported: boolean;
    requires_approval: boolean;
  };

  let cfg: Config = {
    model_name: "ggml-large-v3-turbo-q5_0.bin",
    magic_word: "genie",
    clear_word: "delete",
    coding_mode: true,
    clean_fillers: true,
    voice_keys: true,
    custom_vocab: "",
    hotkey_enabled: true,
    triggers: [{ kind: "key", code: 0x0a, label: "§" }],
    submit_triggers: [],
    language: "auto",
    input_device: "",
  };
  let audioInputs: AudioInputState = {
    devices: [],
    resolved: { uid: "", name: "", transport: "" },
  };
  let perms: Permissions = { microphone: false, accessibility: false };
  let launch: LaunchAtLogin = { enabled: false, supported: true, requires_approval: false };
  let launchError = "";
  let models: ModelEntry[] = [];
  let progress: Progress = { filename: "", downloaded: 0, total: 0, done: false };
  let recording = false;
  let modelReady = false;
  let modelLoading = false;
  let pollHandle: number | undefined;
  let errorMsg = "";

  let captureTarget: "" | "toggle" | "submit" = "";
  let captureError = "";

  $: hasModel = models.find((m) => m.filename === cfg.model_name)?.downloaded ?? false;
  $: allPermsGranted = perms.microphone && perms.accessibility;
  $: isDisconnectedSelection =
    cfg.input_device !== "" &&
    cfg.input_device !== "system_default" &&
    !audioInputs.devices.some((d) => d.uid === cfg.input_device);

  function normalizeConfig(raw: Partial<Config>): Config {
    return {
      model_name: raw.model_name ?? "ggml-large-v3-turbo-q5_0.bin",
      magic_word: raw.magic_word ?? "genie",
      clear_word: raw.clear_word ?? "delete",
      coding_mode: raw.coding_mode ?? true,
      clean_fillers: raw.clean_fillers ?? true,
      voice_keys: raw.voice_keys ?? true,
      custom_vocab: raw.custom_vocab ?? "",
      hotkey_enabled: raw.hotkey_enabled ?? true,
      triggers: raw.triggers ?? [],
      submit_triggers: raw.submit_triggers ?? [],
      language: raw.language ?? "auto",
      input_device: raw.input_device ?? "",
    };
  }

  async function refresh() {
    cfg = normalizeConfig(await GetConfig());
    audioInputs = await GetAudioInputs();
    perms = await GetPermissions();
    models = await ListModels();
    progress = await ModelProgress();
    recording = await IsRecording();
    modelReady = await IsModelReady();
    modelLoading = await IsModelLoading();
    launch = await GetLaunchAtLogin();
  }

  async function toggleLaunchAtLogin(e: Event) {
    const target = e.target as HTMLInputElement;
    launchError = "";
    try {
      launch = await SetLaunchAtLogin(target.checked);
    } catch (err: unknown) {
      launchError = String(err);
      launch = await GetLaunchAtLogin();
    }
  }

  onMount(async () => {
    await refresh();
    EventsOn("recording_state", (on: boolean) => (recording = on));
    EventsOn("model_progress", (p: Progress) => {
      progress = p;
      if (p.done) {
        ListModels().then((list) => (models = list));
      }
    });
    EventsOn("model_loading", (on: boolean) => (modelLoading = on));
    EventsOn("model_loaded", () => refresh());
    EventsOn("config_changed", (next: Config) => {
      cfg = normalizeConfig(next);
      captureTarget = "";
      captureError = "";
    });
    EventsOn("trigger_capture_cancelled", () => {
      captureTarget = "";
    });
    EventsOn("error", (msg: string) => (errorMsg = msg));
    pollHandle = window.setInterval(async () => {
      perms = await GetPermissions();
      audioInputs = await GetAudioInputs();
      if (modelLoading || !modelReady) {
        modelReady = await IsModelReady();
        modelLoading = await IsModelLoading();
      }
      if (progress.filename && !progress.done) {
        progress = await ModelProgress();
      }
    }, 1500);
  });

  onDestroy(() => {
    if (pollHandle !== undefined) clearInterval(pollHandle);
    if (captureTarget) CancelTriggerCapture();
    EventsOff("recording_state");
    EventsOff("model_progress");
    EventsOff("model_loading");
    EventsOff("model_loaded");
    EventsOff("config_changed");
    EventsOff("trigger_capture_cancelled");
    EventsOff("error");
  });

  async function save() {
    cfg = normalizeConfig(await SetConfig(cfg as unknown as Parameters<typeof SetConfig>[0]));
    audioInputs = await GetAudioInputs();
  }

  async function startCapture(target: "toggle" | "submit") {
    captureError = "";
    try {
      await StartTriggerCapture(target);
      captureTarget = target;
    } catch (err: unknown) {
      captureTarget = "";
      captureError = String(err);
    }
  }

  async function cancelCapture() {
    await CancelTriggerCapture();
    captureTarget = "";
    captureError = "";
  }

  async function removeTrigger(target: "toggle" | "submit", index: number) {
    captureError = "";
    try {
      const next = await RemoveTrigger(target, index);
      cfg = normalizeConfig(next);
    } catch (err: unknown) {
      captureError = String(err);
    }
  }

  function formatDeviceOption(d: AudioDevice): string {
    const tag = d.transport && d.transport !== "other" ? ` (${d.transport})` : "";
    return `${d.name}${tag}`;
  }

  function fmtSize(bytes: number) {
    if (!bytes) return "—";
    const mb = bytes / (1024 * 1024);
    return mb >= 1024 ? `${(mb / 1024).toFixed(2)} GB` : `${mb.toFixed(0)} MB`;
  }

  function pct(p: Progress) {
    if (!p.total) return 0;
    return Math.min(100, Math.round((p.downloaded / p.total) * 100));
  }

  async function resetAxAccess() {
    errorMsg = "";
    try {
      await ResetAccessibility();
    } catch (err: unknown) {
      errorMsg = String(err);
    }
  }
</script>

<div class="shell">
  <header class="topbar">
    <div class="brand">
      <h1>Genie</h1>
      <div class="status-line" class:recording>
        {#if recording}
          <span class="status-dot rec"></span>
          <span>
            Recording{#if cfg.magic_word} · say "{cfg.magic_word}" to stop{/if}
          </span>
        {:else if modelLoading}
          <span class="status-dot loading"></span>
          <span>Loading model…</span>
        {:else if modelReady}
          <span class="status-dot good"></span>
          <span>Ready</span>
        {:else if hasModel}
          <span class="status-dot"></span>
          <span>Model not loaded</span>
        {:else}
          <span class="status-dot warning"></span>
          <span>Model not installed</span>
        {/if}
      </div>
    </div>

    <button
      class="button {recording ? 'recording' : 'primary'}"
      on:click={ToggleRecording}
      disabled={!modelReady && !recording}
    >
      {#if recording}
        <span class="status-dot rec"></span>
        Stop
      {:else}
        Start
      {/if}
    </button>
  </header>

  <main class="content">
    {#if errorMsg}
      <div class="banner error" role="alert">
        <span class="banner-text">{errorMsg}</span>
        <button class="banner-close" aria-label="Dismiss error" on:click={() => (errorMsg = "")}>×</button>
      </div>
    {/if}

    {#if !hasModel}
      <div class="banner warning">
        <span class="banner-text">No Whisper model installed. Download one below to start dictating.</span>
      </div>
    {/if}

    {#if !allPermsGranted}
      <section class="section first">
        <h2>Permissions</h2>
        <div class="settings-list">
          <div class="settings-item">
            <div class="item-info">
              <div class="item-title">
                <span class="status-dot {perms.microphone ? 'good' : 'warning'}"></span>
                <span class="item-label">Microphone</span>
              </div>
              <div class="item-sub">Required to capture audio</div>
            </div>
            <div class="item-control">
              {#if perms.microphone}
                <span class="state-label granted">Granted</span>
              {:else}
                <button
                  class="button primary"
                  on:click={() => {
                    RequestMicrophone();
                    OpenMicrophonePrefs();
                  }}
                >
                  Grant
                </button>
              {/if}
            </div>
          </div>

          <div class="settings-item">
            <div class="item-info">
              <div class="item-title">
                <span class="status-dot {perms.accessibility ? 'good' : 'warning'}"></span>
                <span class="item-label">Accessibility</span>
              </div>
              <div class="item-sub">Global triggers and pasting into focused inputs</div>
              {#if !perms.accessibility}
                <div class="item-note">
                  Already enabled in System Settings? Click Reset access to clear a stale entry from an earlier build.
                </div>
              {/if}
            </div>
            <div class="item-control">
              {#if perms.accessibility}
                <span class="state-label granted">Granted</span>
              {:else}
                <button
                  class="button primary"
                  on:click={() => {
                    PromptAccessibility();
                    OpenAccessibilityPrefs();
                  }}
                >
                  Grant
                </button>
              {/if}
              <button class="button quiet" on:click={resetAxAccess}>Reset access</button>
            </div>
          </div>
        </div>
      </section>
    {/if}

    <section class="section" class:first={allPermsGranted}>
      <h2>Triggers</h2>
      <div class="settings-list">
        <div class="settings-item stacked">
          <div class="item-head">
            <div class="item-info">
              <span class="item-label">Record</span>
              <span class="item-sub">
                {#if captureTarget === "toggle"}
                  Press any key, mouse button, or modifier · Esc to cancel
                {:else}
                  Keys, mouse side or middle buttons, or lone modifier taps
                {/if}
              </span>
            </div>
            <div class="item-control">
              {#if captureTarget === "toggle"}
                <button class="button" on:click={cancelCapture}>Cancel</button>
              {:else}
                <button class="button" on:click={() => startCapture("toggle")}>+ Add</button>
              {/if}
            </div>
          </div>

          <div class="trigger-list">
            {#each cfg.triggers as t, i}
              <span class="trigger-chip">
                <span>{t.label}</span>
                <button
                  class="chip-remove"
                  title="Remove trigger"
                  aria-label="Remove {t.label}"
                  on:click={() => removeTrigger("toggle", i)}
                >
                  ×
                </button>
              </span>
            {/each}
            {#if captureTarget === "toggle"}
              <span class="trigger-chip capturing">Listening…</span>
            {:else if cfg.triggers.length === 0}
              <span class="empty-hint">None set — click + Add or use the menu bar icon</span>
            {/if}
          </div>
        </div>

        <div class="settings-item stacked">
          <div class="item-head">
            <div class="item-info">
              <span class="item-label">Submit (Enter)</span>
              <span class="item-sub">
                {#if captureTarget === "submit"}
                  Press any key, mouse button, or modifier · Esc to cancel
                {:else}
                  Presses Return · finishes and sends if recording
                {/if}
              </span>
            </div>
            <div class="item-control">
              {#if captureTarget === "submit"}
                <button class="button" on:click={cancelCapture}>Cancel</button>
              {:else}
                <button class="button" on:click={() => startCapture("submit")}>+ Add</button>
              {/if}
            </div>
          </div>

          <div class="trigger-list">
            {#each cfg.submit_triggers as t, i}
              <span class="trigger-chip">
                <span>{t.label}</span>
                <button
                  class="chip-remove"
                  title="Remove trigger"
                  aria-label="Remove {t.label}"
                  on:click={() => removeTrigger("submit", i)}
                >
                  ×
                </button>
              </span>
            {/each}
            {#if captureTarget === "submit"}
              <span class="trigger-chip capturing">Listening…</span>
            {:else if cfg.submit_triggers.length === 0}
              <span class="empty-hint">None set</span>
            {/if}
          </div>
        </div>

        {#if captureError}
          <p class="section-error">{captureError}</p>
        {/if}

        <div class="settings-item">
          <div class="item-info">
            <span class="item-label">Global triggers</span>
            <span class="item-sub">Turn off to pass trigger keys and buttons through normally</span>
          </div>
          <label class="toggle">
            <input type="checkbox" bind:checked={cfg.hotkey_enabled} on:change={save} />
            <span class="switch"></span>
          </label>
        </div>
      </div>
    </section>

    <section class="section">
      <h2>Audio</h2>
      <div class="settings-list">
        <div class="settings-item">
          <div class="item-info">
            <span class="item-label">Microphone</span>
            <span class="item-sub">
              {#if audioInputs.resolved.name}
                {#if audioInputs.resolved.skipped_default}
                  Using <strong>{audioInputs.resolved.name}</strong> · skipping {audioInputs.resolved.skipped_default}
                {:else}
                  Using <strong>{audioInputs.resolved.name}</strong>
                {/if}
              {:else}
                No input device detected
              {/if}
            </span>
          </div>
          <select class="settings-select mic-select" bind:value={cfg.input_device} on:change={save}>
            <option value="">Auto (avoid Bluetooth)</option>
            <option value="system_default">System default</option>
            {#each audioInputs.devices as d}
              <option value={d.uid}>{formatDeviceOption(d)}</option>
            {/each}
            {#if isDisconnectedSelection}
              <option value={cfg.input_device}>Saved mic (disconnected)</option>
            {/if}
          </select>
        </div>
      </div>
    </section>

    <section class="section">
      <h2>Dictation</h2>
      <div class="settings-list">
        <div class="settings-item">
          <div class="item-info">
            <span class="item-label">Language</span>
            <span class="item-sub">Pin a language for faster transcription</span>
          </div>
          <select class="settings-select lang-select" bind:value={cfg.language} on:change={save}>
            <option value="auto">Auto-detect</option>
            <option value="en">English</option>
            <option value="fi">Finnish</option>
            <option value="sv">Swedish</option>
            <option value="de">German</option>
            <option value="fr">French</option>
            <option value="es">Spanish</option>
          </select>
        </div>

        <div class="settings-item">
          <div class="item-info">
            <span class="item-label">Coding mode</span>
            <span class="item-sub">
              Converts spoken symbols (slash → /, brackets, operators, file extensions)
            </span>
          </div>
          <label class="toggle">
            <input type="checkbox" bind:checked={cfg.coding_mode} on:change={save} />
            <span class="switch"></span>
          </label>
        </div>

        <div class="settings-item">
          <div class="item-info">
            <span class="item-label">Voice keys</span>
            <span class="item-sub">
              Say Esc, Enter/Send, Tab, Shift+Tab, Backspace, Undo, or arrows alone to press them
            </span>
          </div>
          <label class="toggle">
            <input type="checkbox" bind:checked={cfg.voice_keys} on:change={save} />
            <span class="switch"></span>
          </label>
        </div>

        <div class="settings-item">
          <div class="item-info">
            <span class="item-label">Clean fillers</span>
            <span class="item-sub">Strips ellipses (…) and hesitations like "uh", "um", "hmm"</span>
          </div>
          <label class="toggle">
            <input type="checkbox" bind:checked={cfg.clean_fillers} on:change={save} />
            <span class="switch"></span>
          </label>
        </div>

        <div class="settings-item">
          <div class="item-info">
            <span class="item-label">Stop word</span>
            <span class="item-sub">Say this to stop recording</span>
          </div>
          <input
            type="text"
            class="settings-input compact"
            bind:value={cfg.magic_word}
            on:change={save}
            placeholder="genie"
          />
        </div>

        <div class="settings-item">
          <div class="item-info">
            <span class="item-label">Clear input word</span>
            <span class="item-sub">Say alone to clear the focused input</span>
          </div>
          <input
            type="text"
            class="settings-input compact"
            bind:value={cfg.clear_word}
            on:change={save}
            placeholder="Off"
          />
        </div>

        <div class="settings-item stacked">
          <div class="item-info">
            <span class="item-label">Custom vocabulary</span>
            <span class="item-sub">Extra project names or terms to help Whisper recognize them</span>
          </div>
          <input
            type="text"
            class="settings-input full"
            bind:value={cfg.custom_vocab}
            on:change={save}
            placeholder="e.g. Railocale, Railwork, Godot"
          />
        </div>
      </div>
    </section>

    <section class="section">
      <h2>Models</h2>
      <div class="settings-list">
        {#each models as m}
          {@const downloading = progress.filename === m.filename && !progress.done}
          {@const active = m.filename === cfg.model_name}
          <div class="settings-item">
            <div class="item-info">
              <div class="item-title">
                <span class="status-dot {m.downloaded ? 'good' : 'idle'}"></span>
                <span class="item-label">{m.label}</span>
              </div>
              <span class="mono-sub">{m.filename}</span>
              {#if downloading}
                <div class="progress-wrap">
                  <div class="progress-track">
                    <div class="progress-fill" style="width: {pct(progress)}%"></div>
                  </div>
                  <div class="progress-meta">
                    {fmtSize(progress.downloaded)} / {fmtSize(progress.total)} · {pct(progress)}%
                  </div>
                </div>
              {:else if progress.filename === m.filename && progress.done && progress.error}
                <div class="inline-error">{progress.error}</div>
              {/if}
            </div>

            <div class="item-control">
              {#if downloading}
                <button class="button" on:click={CancelDownload}>Cancel</button>
              {:else if m.downloaded}
                {#if active}
                  <span class="state-pill" class:loading={modelLoading}>
                    {modelLoading ? "Loading…" : "Active"}
                  </span>
                {:else}
                  <button
                    class="button"
                    on:click={() => {
                      cfg.model_name = m.filename;
                      save();
                    }}
                  >
                    Use
                  </button>
                {/if}
              {:else}
                <button
                  class="button {active && !hasModel ? 'primary' : ''}"
                  on:click={() => DownloadModel(m.filename)}
                >
                  Download
                </button>
              {/if}
            </div>
          </div>
        {/each}
      </div>
    </section>

    <section class="section">
      <h2>App</h2>
      <div class="settings-list">
        <div class="settings-item">
          <div class="item-info">
            <span class="item-label">Launch at login</span>
            <span class="item-sub">
              {#if !launch.supported}
                Requires macOS 13 or newer
              {:else if launch.requires_approval}
                Approve in System Settings → General → Login Items to enable
              {:else}
                Start Genie automatically when you log in
              {/if}
            </span>
            {#if launchError}
              <p class="inline-error">{launchError}</p>
            {/if}
          </div>
          <label class="toggle">
            <input
              type="checkbox"
              checked={launch.enabled}
              disabled={!launch.supported}
              on:change={toggleLaunchAtLogin}
            />
            <span class="switch"></span>
          </label>
        </div>
      </div>
    </section>

    <footer class="footer">
      {#if allPermsGranted}
        <div class="footer-perms">
          <span class="perm-status">
            <span class="status-dot good"></span>
            Mic &amp; Accessibility granted
          </span>
          <button class="button quiet" on:click={resetAxAccess}>Reset access</button>
        </div>
      {/if}

      <div class="footer-actions">
        <button class="button" on:click={HideWindow}>Close</button>
        <button class="button quiet" on:click={QuitApp}>Quit</button>
      </div>
    </footer>
  </main>
</div>
