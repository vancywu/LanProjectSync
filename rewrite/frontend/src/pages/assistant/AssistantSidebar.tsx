import { useEffect, useMemo, useRef, useState } from "react";
import type { MouseEvent as ReactMouseEvent } from "react";
import type { AssistantView } from "@/api";
import {
  CheckIcon,
  CloseIcon,
  DownloadIcon,
  EditIcon,
  FishLogo,
  FolderClosedIcon,
  FolderOpenIcon,
  MoreDotsIcon,
  NewChatIcon,
  PanelLeftIcon,
  PinIcon,
  PlusIcon,
  SearchIcon,
  SettingsGearIcon,
  SlidersIcon,
  TriangleArrowIcon,
} from "./icons";
import type {
  AssistantPreferences,
  SessionFilterMode,
  SessionGroupMode,
  SessionMetadataMap,
} from "./types";

interface ProjectItem {
  id: string;
  name: string;
}

interface SessionEntry {
  id: string;
  title: string;
  rawTitle: string;
  pinned: boolean;
  archived: boolean;
  workspaceKey: string;
  workspaceLabel: string;
  isCurrent: boolean;
  isRunning: boolean;
  hasApproval: boolean;
}

interface AssistantSidebarProps {
  view: AssistantView;
  projects: readonly ProjectItem[];
  selectedModel: string;
  activeProjectId: string;
  busy: boolean;
  prefs: AssistantPreferences;
  sessionMeta: SessionMetadataMap;
  onToggleCollapse: () => void;
  onResizeWidth: (width: number) => void;
  onNewConversation: (projectId?: string) => void;
  onResumeConversation: (conversationId: string) => void;
  onSelectProject: (projectId: string) => void;
  onUpdatePrefs: (patch: Partial<AssistantPreferences>) => void;
  onUpdateSessionMeta: (id: string, patch: Partial<SessionMetadataMap[string]>) => void;
  onInstallRuntime: () => void;
  onCancelInstall: () => void;
  onOpenSettings: () => void;
  onLogout: () => void;
}

export default function AssistantSidebar({
  view,
  projects,
  selectedModel,
  activeProjectId,
  busy,
  prefs,
  sessionMeta,
  onToggleCollapse,
  onResizeWidth,
  onNewConversation,
  onResumeConversation,
  onSelectProject,
  onUpdatePrefs,
  onUpdateSessionMeta,
  onInstallRuntime,
  onCancelInstall,
  onOpenSettings,
  onLogout,
}: AssistantSidebarProps) {
  const [searchOpen, setSearchOpen] = useState(false);
  const [searchQuery, setSearchQuery] = useState("");
  const [viewMenuOpen, setViewMenuOpen] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [editingTitle, setEditingTitle] = useState("");
  const [openMenuId, setOpenMenuId] = useState<string | null>(null);
  const [collapsedGroups, setCollapsedGroups] = useState<Record<string, boolean>>({});
  const [dragging, setDragging] = useState(false);
  const searchInputRef = useRef<HTMLInputElement>(null);
  const viewMenuRef = useRef<HTMLDivElement>(null);
  const rowMenuRef = useRef<HTMLDivElement>(null);

  const collapsed = prefs.sidebarCollapsed;
  const canStartNew = !busy && !!selectedModel && (!activeProjectId || view.runtime.installed);

  useEffect(() => {
    if (!viewMenuOpen && !openMenuId) return;
    function onPointerDown(e: MouseEvent) {
      const target = e.target as Node;
      if (viewMenuOpen && viewMenuRef.current && !viewMenuRef.current.contains(target)) {
        setViewMenuOpen(false);
      }
      if (openMenuId && rowMenuRef.current && !rowMenuRef.current.contains(target)) {
        setOpenMenuId(null);
      }
    }
    document.addEventListener("mousedown", onPointerDown);
    return () => document.removeEventListener("mousedown", onPointerDown);
  }, [viewMenuOpen, openMenuId]);

  function startResize(event: ReactMouseEvent<HTMLDivElement>) {
    if (collapsed) return;
    event.preventDefault();
    setDragging(true);
    const startX = event.clientX;
    const startWidth = prefs.sidebarWidth;
    function onMove(moveEvent: MouseEvent) {
      const next = Math.min(420, Math.max(200, startWidth + (moveEvent.clientX - startX)));
      onResizeWidth(next);
    }
    function onUp() {
      setDragging(false);
      window.removeEventListener("mousemove", onMove);
      window.removeEventListener("mouseup", onUp);
    }
    window.addEventListener("mousemove", onMove);
    window.addEventListener("mouseup", onUp);
  }

  function expandAndSearch() {
    if (collapsed) onToggleCollapse();
    setSearchOpen(true);
    window.setTimeout(() => searchInputRef.current?.focus(), 60);
  }

  const sessions = useMemo<SessionEntry[]>(() => {
    const rawList = view.conversations || [];
    const list: SessionEntry[] = rawList.map((conv) => {
      const meta = sessionMeta[conv.id] || {};
      const isCurrent = view.conversationId === conv.id;
      const projId = isCurrent
        ? (projects.find((p) => p.name === view.project)?.id || meta.projectId || "")
        : (meta.projectId || "");
      const projName = projId ? (projects.find((p) => p.id === projId)?.name || (isCurrent ? view.project : "")) : (isCurrent ? view.project : "");
      return {
        id: conv.id,
        rawTitle: conv.title,
        title: meta.customTitle || conv.title || "新对话",
        pinned: meta.pinned === true,
        archived: meta.archived === true,
        workspaceKey: projId || "__web__",
        workspaceLabel: projName ? `项目 · ${projName}` : "网页对话",
        isCurrent,
        isRunning: isCurrent && view.operation === "send",
        hasApproval: isCurrent && !!view.approval,
      };
    });

    const q = searchQuery.trim().toLowerCase();
    const filtered = list.filter((item) => {
      if (prefs.filterMode === "archived") {
        if (!item.archived) return false;
      } else if (prefs.filterMode === "pinned") {
        if (!item.pinned || item.archived) return false;
      } else if (item.archived) {
        return false;
      }
      if (!q) return true;
      return item.title.toLowerCase().includes(q) || item.workspaceLabel.toLowerCase().includes(q);
    });

    return filtered.sort((a, b) => {
      if (a.pinned !== b.pinned) return a.pinned ? -1 : 1;
      return 0;
    });
  }, [view.conversations, view.conversationId, view.project, view.operation, view.approval, sessionMeta, projects, searchQuery, prefs.filterMode]);

  const workspaceGroups = useMemo(() => {
    const map = new Map<string, { key: string; label: string; projectId: string; items: SessionEntry[] }>();
    // Ensure current scope and configured projects appear as workspace headers when grouping.
    map.set("__web__", { key: "__web__", label: "网页对话", projectId: "", items: [] });
    for (const p of projects) {
      map.set(p.id, { key: p.id, label: p.name, projectId: p.id, items: [] });
    }
    for (const s of sessions) {
      const existing = map.get(s.workspaceKey);
      if (existing) {
        existing.items.push(s);
      } else {
        map.set(s.workspaceKey, {
          key: s.workspaceKey,
          label: s.workspaceLabel,
          projectId: s.workspaceKey === "__web__" ? "" : s.workspaceKey,
          items: [s],
        });
      }
    }
    return Array.from(map.values()).filter((g) => g.items.length > 0 || g.projectId === activeProjectId || g.key === "__web__");
  }, [sessions, projects, activeProjectId]);

  function commitRename(id: string) {
    const trimmed = editingTitle.trim();
    onUpdateSessionMeta(id, { customTitle: trimmed || undefined });
    setEditingId(null);
  }

  function renderSessionRow(entry: SessionEntry, nested: boolean) {
    const isEditing = editingId === entry.id;
    const isMenuOpen = openMenuId === entry.id;
    return (
      <div
        key={entry.id}
        className="dsh-session-row"
        data-nested={nested ? "true" : undefined}
        data-selected={entry.isCurrent ? "true" : undefined}
        data-menu-open={isMenuOpen ? "true" : undefined}
        role="button"
        tabIndex={0}
        aria-current={entry.isCurrent ? "true" : undefined}
        title={entry.title}
        onClick={() => {
          if (!isEditing && !busy && !entry.isCurrent) {
            onResumeConversation(entry.id);
          }
        }}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !isEditing && !busy && !entry.isCurrent) {
            onResumeConversation(entry.id);
          } else if (e.key === "F2" && !isEditing) {
            e.preventDefault();
            setEditingId(entry.id);
            setEditingTitle(entry.title);
          }
        }}
        onContextMenu={(e) => {
          e.preventDefault();
          setOpenMenuId(isMenuOpen ? null : entry.id);
        }}
      >
        {(entry.isRunning || entry.hasApproval) && (
          <span
            className="dsh-session-dot"
            data-pulse="true"
            style={entry.hasApproval ? { background: "var(--dsw-alias-state-warn-primary)" } : undefined}
            title={entry.hasApproval ? "等待确认" : "正在生成"}
          />
        )}
        {isEditing ? (
          <input
            className="dsh-rename-input"
            value={editingTitle}
            autoFocus
            aria-label="重命名会话"
            onClick={(e) => e.stopPropagation()}
            onChange={(e) => setEditingTitle(e.target.value)}
            onKeyDown={(e) => {
              e.stopPropagation();
              if (e.key === "Enter") commitRename(entry.id);
              else if (e.key === "Escape") setEditingId(null);
            }}
            onBlur={() => commitRename(entry.id)}
          />
        ) : (
          <span className="dsh-session-title">{entry.title}</span>
        )}
        {!isEditing && (
          <div className="dsh-row-actions" onClick={(e) => e.stopPropagation()}>
            <button
              type="button"
              className="dsh-row-action-btn"
              title={entry.pinned ? "取消置顶" : "置顶会话"}
              aria-label={entry.pinned ? "取消置顶" : "置顶会话"}
              onClick={() => onUpdateSessionMeta(entry.id, { pinned: !entry.pinned })}
            >
              <PinIcon size={13} filled={entry.pinned} />
            </button>
            <button
              type="button"
              className="dsh-row-action-btn"
              title="更多操作"
              aria-label="更多操作"
              aria-expanded={isMenuOpen}
              onClick={() => setOpenMenuId(isMenuOpen ? null : entry.id)}
            >
              <MoreDotsIcon size={13} />
            </button>
          </div>
        )}
        {isMenuOpen && (
          <div
            ref={rowMenuRef}
            className="dsh-menu-surface"
            style={{ top: "34px", right: "4px", minWidth: "152px" }}
            onClick={(e) => e.stopPropagation()}
          >
            <button
              type="button"
              className="dsh-menu-option"
              onClick={() => {
                setOpenMenuId(null);
                setEditingId(entry.id);
                setEditingTitle(entry.title);
              }}
            >
              <span>重命名</span>
              <EditIcon size={13} />
            </button>
            <button
              type="button"
              className="dsh-menu-option"
              onClick={() => {
                onUpdateSessionMeta(entry.id, { pinned: !entry.pinned });
                setOpenMenuId(null);
              }}
            >
              <span>{entry.pinned ? "取消置顶" : "置顶"}</span>
              <PinIcon size={13} filled={entry.pinned} />
            </button>
            <button
              type="button"
              className="dsh-menu-option"
              onClick={() => {
                onUpdateSessionMeta(entry.id, { archived: !entry.archived });
                setOpenMenuId(null);
              }}
            >
              <span>{entry.archived ? "取消归档" : "归档"}</span>
            </button>
          </div>
        )}
      </div>
    );
  }

  return (
    <aside className="dsh-sidebar-col" aria-label="助手会话栏">
      <div className={`dsh-sidebar quiet-bars${collapsed ? " collapsed" : ""}`}>
        {/* Brand + Collapse Toggle */}
        <div className="dsh-logo-row">
          {collapsed ? (
            <button
              type="button"
              className="dsh-icon-btn dsh-rail-toggle"
              aria-label="展开会话栏"
              title="展开会话栏 (Ctrl+B)"
              onClick={onToggleCollapse}
            >
              <span className="dsh-rail-fish-glyph">
                <FishLogo size={22} />
              </span>
              <span className="dsh-rail-expand-glyph">
                <PanelLeftIcon size={18} />
              </span>
            </button>
          ) : (
            <>
              <button
                type="button"
                className="dsh-brand-btn"
                title="新对话"
                disabled={!canStartNew}
                onClick={() => onNewConversation()}
              >
                <FishLogo size={22} />
                <span className="dsh-brand-name">DeepSeek</span>
                <span className="dsh-brand-pill">Harness</span>
              </button>
              <button
                type="button"
                className="dsh-icon-btn"
                aria-label="收起会话栏"
                title="收起会话栏 (Ctrl+B)"
                onClick={onToggleCollapse}
              >
                <PanelLeftIcon size={16} />
              </button>
            </>
          )}
        </div>

        {/* New Conversation Button */}
        <div className="dsh-new-session-row">
          {collapsed ? (
            <button
              type="button"
              className="dsh-rail-btn"
              aria-label="新对话"
              title="新对话 (Alt+N)"
              disabled={!canStartNew}
              onClick={() => onNewConversation()}
            >
              <NewChatIcon size={18} />
            </button>
          ) : (
            <button
              type="button"
              className="dsh-new-session-btn"
              disabled={!canStartNew}
              onClick={() => onNewConversation()}
            >
              <span className="dsh-new-session-left">
                <NewChatIcon size={15} />
                <span>新对话</span>
              </span>
              <span className="dsh-shortcut-hint" aria-hidden="true">Alt+N</span>
            </button>
          )}
        </div>

        {/* Collapsed Rail Search Trigger */}
        {collapsed && (
          <button
            type="button"
            className="dsh-rail-btn"
            aria-label="搜索会话"
            title="搜索会话"
            onClick={expandAndSearch}
          >
            <SearchIcon size={18} />
          </button>
        )}

        {/* Expanded Workspaces & Sessions Browser */}
        {!collapsed && (
          <div className="dsh-sidebar-scroll">
            <div className="dsh-section-header">
              <span className="dsh-section-label" data-hidden={searchOpen ? "true" : undefined}>
                工作区与会话
              </span>
              <div className="dsh-sidebar-search-box">
                {searchOpen ? (
                  <div className="dsh-sidebar-search-pill">
                    <SearchIcon size={13} />
                    <input
                      ref={searchInputRef}
                      value={searchQuery}
                      placeholder="搜索会话…"
                      aria-label="搜索会话"
                      onChange={(e) => setSearchQuery(e.target.value)}
                      onKeyDown={(e) => {
                        if (e.key === "Escape") {
                          setSearchQuery("");
                          setSearchOpen(false);
                        }
                      }}
                    />
                    <button
                      type="button"
                      className="dsh-row-action-btn"
                      aria-label="清除搜索"
                      onClick={() => {
                        setSearchQuery("");
                        setSearchOpen(false);
                      }}
                    >
                      <CloseIcon size={11} />
                    </button>
                  </div>
                ) : (
                  <>
                    <button
                      type="button"
                      className="dsh-icon-btn"
                      aria-label="搜索会话"
                      title="搜索会话"
                      onClick={expandAndSearch}
                    >
                      <SearchIcon size={14} />
                    </button>
                    <div ref={viewMenuRef} style={{ position: "relative" }}>
                      <button
                        type="button"
                        className="dsh-icon-btn"
                        aria-label="视图选项"
                        title="分组与筛选"
                        aria-expanded={viewMenuOpen}
                        onClick={() => setViewMenuOpen((v) => !v)}
                      >
                        <SlidersIcon size={14} />
                      </button>
                      {viewMenuOpen && (
                        <div className="dsh-menu-surface" style={{ top: "32px", right: 0, minWidth: "184px" }}>
                          <div className="dsh-menu-group-label">列表组织方式</div>
                          {(
                            [
                              ["workspace", "按工作区分组"],
                              ["flat", "按列表平铺"],
                            ] as [SessionGroupMode, string][]
                          ).map(([mode, label]) => (
                            <button
                              key={mode}
                              type="button"
                              className="dsh-menu-option"
                              onClick={() => {
                                onUpdatePrefs({ groupMode: mode });
                                setViewMenuOpen(false);
                              }}
                            >
                              <span>{label}</span>
                              {prefs.groupMode === mode && <CheckIcon size={13} />}
                            </button>
                          ))}
                          <div className="dsh-menu-group-label">会话筛选</div>
                          {(
                            [
                              ["all", "全部会话"],
                              ["pinned", "仅置顶会话"],
                              ["archived", "已归档会话"],
                            ] as [SessionFilterMode, string][]
                          ).map(([filter, label]) => (
                            <button
                              key={filter}
                              type="button"
                              className="dsh-menu-option"
                              onClick={() => {
                                onUpdatePrefs({ filterMode: filter });
                                setViewMenuOpen(false);
                              }}
                            >
                              <span>{label}</span>
                              {prefs.filterMode === filter && <CheckIcon size={13} />}
                            </button>
                          ))}
                        </div>
                      )}
                    </div>
                  </>
                )}
              </div>
            </div>

            <nav className="dsh-session-list dsh-scrollable" aria-label="会话">
              {prefs.groupMode === "flat" || searchQuery.trim() !== "" ? (
                sessions.length > 0 ? (
                  sessions.map((entry) => renderSessionRow(entry, false))
                ) : (
                  <div className="dsh-sidebar-empty">
                    {searchQuery ? "没有匹配的会话" : prefs.filterMode === "archived" ? "暂无已归档会话" : "发送首条消息以创建会话"}
                  </div>
                )
              ) : (
                workspaceGroups.map((group) => {
                  const isOpen = !collapsedGroups[group.key];
                  const isActiveScope = activeProjectId === group.projectId;
                  return (
                    <div key={group.key} className="dsh-workspace-group">
                      <div
                        className="dsh-project-row"
                        role="button"
                        tabIndex={0}
                        aria-expanded={isOpen}
                        onClick={() => setCollapsedGroups((prev) => ({ ...prev, [group.key]: isOpen }))}
                        onKeyDown={(e) => {
                          if (e.key === "Enter" || e.key === " ") {
                            e.preventDefault();
                            setCollapsedGroups((prev) => ({ ...prev, [group.key]: isOpen }));
                          }
                        }}
                      >
                        <span className="dsh-project-slot">
                          <span className="dsh-project-folder">
                            {isOpen ? (
                              <FolderOpenIcon
                                size={15}
                                className={isActiveScope ? undefined : undefined}
                              />
                            ) : (
                              <FolderClosedIcon size={15} />
                            )}
                          </span>
                          <span className="dsh-project-chevron">
                            <span className="dsh-arrow" data-open={isOpen ? "true" : "false"}>
                              <TriangleArrowIcon size={10} />
                            </span>
                          </span>
                        </span>
                        <span
                          className="dsh-project-title"
                          style={isActiveScope ? { color: "var(--dsw-alias-state-business-primary)" } : undefined}
                        >
                          {group.label}
                        </span>
                        <button
                          type="button"
                          className="dsh-row-action-btn dsh-project-add"
                          title={`在「${group.label}」新建对话`}
                          aria-label={`在「${group.label}」新建对话`}
                          disabled={busy}
                          onClick={(e) => {
                            e.stopPropagation();
                            onSelectProject(group.projectId);
                            if (selectedModel && (!group.projectId || view.runtime.installed)) {
                              onNewConversation(group.projectId);
                            }
                          }}
                        >
                          <PlusIcon size={12} />
                        </button>
                      </div>
                      {isOpen && group.items.map((entry) => renderSessionRow(entry, true))}
                    </div>
                  );
                })
              )}
            </nav>
          </div>
        )}

        {/* Sidebar Footer: Runtime + Settings + Logout */}
        <div className="dsh-sidebar-foot" style={collapsed ? { marginTop: "auto", alignItems: "center" } : undefined}>
          {!collapsed && activeProjectId && !view.runtime.installed && (
            <div className="dsh-runtime-card">
              <div className="dsh-foot-row">
                <span>DeepSeek Harness {view.runtime.version}</span>
              </div>
              {!view.runtime.node ? (
                <span style={{ color: "var(--dsw-alias-state-warn-primary)" }}>需要 Node.js 24.9 或更新版本。</span>
              ) : view.operation === "install" ? (
                <button type="button" className="dsh-btn" onClick={onCancelInstall}>
                  取消安装
                </button>
              ) : (
                <button type="button" className="dsh-btn primary" disabled={busy} onClick={onInstallRuntime}>
                  <DownloadIcon size={13} />
                  <span>安装 DeepSeek Harness</span>
                </button>
              )}
            </div>
          )}
          {collapsed ? (
            <>
              <button
                type="button"
                className="dsh-rail-btn"
                title="工作台偏好设置"
                aria-label="工作台偏好设置"
                onClick={onOpenSettings}
              >
                <SettingsGearIcon size={17} />
              </button>
            </>
          ) : (
            <>
              <button type="button" className="dsh-foot-btn" onClick={onOpenSettings}>
                <SettingsGearIcon size={15} />
                <span>偏好与快捷键</span>
              </button>
              <button type="button" className="dsh-foot-btn danger" disabled={busy} onClick={onLogout}>
                <CloseIcon size={14} />
                <span>退出网页登录</span>
              </button>
            </>
          )}
        </div>
      </div>

      {!collapsed && (
        <div
          className="dsh-resize-handle"
          data-dragging={dragging ? "true" : undefined}
          onMouseDown={startResize}
          role="separator"
          aria-orientation="vertical"
          aria-label="调整会话栏宽度"
        />
      )}
    </aside>
  );
}
