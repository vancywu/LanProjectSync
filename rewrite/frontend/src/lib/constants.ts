// Centralized frontend constants. Consolidates magic numbers and default
// values that were previously hardcoded across pages and the API layer, so
// there is a single source of truth for each value.

// ---- Device / network -----------------------------------------------------

// Default LAN host service port. Must match internal/app/app.go.
export const DEFAULT_PORT = 47831;
// Example address shown in device-address input placeholders.
export const DEVICE_PLACEHOLDER_ADDRESS = "192.168.1.20";

// A device is considered online if it was seen within this many seconds.
export const DEVICE_ONLINE_SECONDS = 14;

// ---- Host metrics ---------------------------------------------------------

// Host metrics are cached for this long before a re-fetch is allowed.
export const METRICS_CACHE_MS = 60_000;
// How often host metrics are re-polled in the background.
export const METRICS_POLL_MS = 30_000;
// Maximum number of metric hosts rendered per device.
export const MAX_METRIC_HOSTS = 12;

// ---- Remote desktop -------------------------------------------------------

// Give a remote-desktop connect request this long to be approved before it
// is treated as timed out.
export const REMOTE_DESKTOP_CONNECT_TIMEOUT_MS = 30_000;

// ---- Assistant ------------------------------------------------------------

// Collapsed conversation list shows at most this many items before the user expands.
export const COLLAPSED_CONVERSATION_LIMIT = 12;
//
// How often the assistant state is polled while the page is visible.
export const ASSISTANT_POLL_MS = 1200;

// ---- Terminal -------------------------------------------------------------

// How often the terminal monitor polls host metrics.
export const TERMINAL_MONITOR_POLL_MS = 3_000;
// Terminal scrollback buffer size (lines).
export const TERMINAL_SCROLLBACK = 10_000;
// Reconnect backoff: delay = min(RETRY_BASE * attempts, RETRY_MAX).
export const TERMINAL_RETRY_BASE_MS = 600;
export const TERMINAL_RETRY_MAX_MS = 4_000;

// ---- Network profile defaults ---------------------------------------------

// Defaults for a new network profile (browser automation).
export const DEFAULT_NETWORK_SSID = "HNPI-STU";
export const DEFAULT_NETWORK_URL = "http://192.168.0.123";

// ---- API ------------------------------------------------------------------

// Default request timeout for HTTP API calls (browser mode).
export const API_REQUEST_TIMEOUT_MS = 60_000;

// ---- Storage keys ---------------------------------------------------------

// localStorage keys used to persist user preferences. Centralized so a key
// rename only happens in one place.
export const STORAGE_KEYS = {
  // Color mode ("light" | "dark").
  theme: "lps.theme",
  // File grid view ("details" | "icons"); append the pane side.
  filesViewPrefix: "lps.files.view.",
  // Assistant sidebar hidden preference.
  assistantSidebarHidden: "lps.assistant.sidebar.hidden",
  // Files split ratio (0..1).
  filesSplit: "lps.files.split",
  // Terminal quick-command list (JSON).
  quickCommands: "lps.quick.commands.v1",
} as const;
