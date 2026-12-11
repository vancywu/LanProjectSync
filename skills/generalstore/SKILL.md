---
name: generalstore
description: Use the GeneralStore MCP server to inspect authorized paired devices and projects, preview and execute project synchronization, send project files or folders, and track or cancel the resulting jobs.
---

# GeneralStore

Use the desktop app's **设置 → AI 接入** page for the MCP configuration and access grants. The connection points to the running GeneralStore instance and its data directory. The setup guide is [Harness 配置与命令行](../../docs/HARNESS-INTEGRATION.md#6-harness-配置与命令行).

- Resolve device and project IDs with `gs_list_peers` and `gs_list_projects`. For browsing, use `gs_list_remote_files` and the returned cursor. Paths are relative to the project and use `/` separators.
- For project synchronization, call `gs_sync_preview` with `push` or `pull`, then use `gs_job_status` to get the `preview_id` and change counts. Explain the destination and the overwrite or deletion counts when showing the preview. Set `mirror: true` only when the user requests mirror synchronization.
- To submit an execution requested by the user, call `gs_sync_execute` with the ready `preview_id` and a generated 32-character lowercase hexadecimal `request_id`. To send a file or folder independently, call `gs_send` with its local project ID, relative path, peer ID and a fresh `request_id`. The receiver selects the destination for independent sends.
- Both desktops must approve any transfer. Tell the user which approval is pending, then follow the `job_id` with `gs_job_status` in the same session. Reuse the original parameters and `request_id` if a submission reply is lost. Query the original job through `gs_job_status` or the desktop history before making a new submission.
- Report the terminal status and applied, skipped and failed counts. Use `next_cursor` for additional result details. Use `gs_job_cancel` for a requested cancellation, and report the settled status. An `interrupted` job with `can_resume` can be continued in desktop history.
