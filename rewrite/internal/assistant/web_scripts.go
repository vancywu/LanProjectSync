package assistant

import _ "embed"

//go:embed web_status.js
var chatStatusScript string

//go:embed web_new_chat.js
var newChatScript string

//go:embed web_send.js
var sendPromptScript string

//go:embed web_snapshot.js
var chatSnapshotScript string

//go:embed web_stop.js
var stopGenerationScript string
