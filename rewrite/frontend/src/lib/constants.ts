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

// ---- Terminal -------------------------------------------------------------

// How often the terminal monitor polls host metrics.
export const TERMINAL_MONITOR_POLL_MS = 3_000;
// Terminal scrollback buffer size (lines).
export const TERMINAL_SCROLLBACK = 10_000;
// Reconnect backoff: delay = min(RETRY_BASE * attempts, RETRY_MAX).
export const TERMINAL_RETRY_BASE_MS = 600;
export const TERMINAL_RETRY_MAX_MS = 4_000;

// ---- Storage keys ---------------------------------------------------------

// localStorage keys used to persist user preferences. Centralized so a key
// rename only happens in one place.
export const STORAGE_KEYS = {
  // Color mode ("light" | "dark").
  theme: "lps.theme",
  // Terminal quick-command list (JSON).
  quickCommands: "lps.quick.commands.v1",
  // Whether the primary left rail is collapsed to icon-only mode ("1" | "0").
  sidebarCollapsed: "lps.sidebar.collapsed",
} as const;
