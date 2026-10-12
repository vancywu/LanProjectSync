"use strict";
const $ = (id) => document.getElementById(id),
  token = location.hash.slice(1) || sessionStorage.getItem("lps-token");
if (token) {
  sessionStorage.setItem("lps-token", token);
  history.replaceState(null, "", location.pathname);
}
let state = null,
  page = "send",
  direction = "push",
  previewPage = 0,
  previewId = null,
  settingsDirty = false,
  signature = {},
  polling = false,
  selectedPaths = new Set();
const titles = {
  send: "发送",
  sync: "同步",
  receive: "接收",
  history: "历史",
  settings: "设置",
};
const human = (n) => {
  let u = ["B", "KB", "MB", "GB", "TB"],
    i = 0;
  while (n >= 1024 && i < 4) {
    n /= 1024;
    i++;
  }
  return n.toFixed(1) + " " + u[i];
};
function node(tag, text, cls) {
  let e = document.createElement(tag);
  if (text !== undefined) e.textContent = text;
  if (cls) e.className = cls;
  return e;
}
function icon(name) {
  let i = node("img");
  i.src = "/icons/" + name + ".svg";
  i.alt = "";
  return i;
}
function button(text, fn, cls = "soft", image) {
  let b = node("button", text, cls);
  if (image) b.prepend(icon(image));
  b.onclick = fn;
  return b;
}
let toastTimer;
function toast(message) {
  $("toast").textContent = message;
  $("toast").hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => ($("toast").hidden = true), 4500);
}
async function api(url, value) {
  const r = await fetch(url, {
    method: value ? "POST" : "GET",
    headers: { "X-LPS-Token": token || "", "Content-Type": "application/json" },
    body: value ? JSON.stringify(value) : undefined,
  });
  const data = await r.json();
  if (!r.ok) throw Error(data.error || "操作失败");
  return data;
}
async function action(name, value = {}) {
  try {
    await api("/api/action", { action: name, value });
    await poll();
  } catch (e) {
    toast(e.message);
  }
}
function confirm(title, description, fn) {
  $("confirm-title").textContent = title;
  $("confirm-description").textContent = description;
  $("confirm-action").onclick = () => {
    $("confirm").close();
    fn();
  };
  $("confirm").showModal();
}
function options(select, items, placeholder) {
  const old = select.value,
    values = JSON.stringify(items);
  if (select.dataset.values === values) return;
  select.dataset.values = values;
  select.replaceChildren();
  if (!items.length) {
    let o = node("option", placeholder);
    o.value = "";
    select.append(o);
  } else
    for (let item of items) {
      let o = node("option", item.name);
      o.value = item.id;
      select.append(o);
    }
  if (items.some((i) => i.id === old)) select.value = old;
  select.disabled = !items.length;
}
function projects() {
  const items = state.projects.map((p) => ({
    id: p.id,
    name: p.name + " · " + p.path,
  }));
  options($("local-project"), items, "先添加本机项目");
  const remote = state.peer?.projects || [];
  options($("remote-project"), remote, "先连接另一台设备");
  if ($("local-project").dataset.previous !== $("local-project").value) {
    $("local-project").dataset.previous = $("local-project").value;
    matchProject();
  }
}
function matchProject() {
  const p = state.projects.find((p) => p.id === $("local-project").value);
  const r = state.peer?.projects?.find((r) => r.name === p?.name);
  if (r) $("remote-project").value = r.id;
}
function devices(id) {
  const key = JSON.stringify([state.devices, state.busy, state.peer?.id]);
  if (signature[id] === key) return;
  signature[id] = key;
  let area = $(id);
  area.replaceChildren();
  let head = node("div", undefined, "card-head");
  head.append(
    node("h2", "附近设备"),
    button("连接设备", () => $("manual").showModal(), "soft", "link"),
  );
  area.append(head);
  let devices = [...state.devices].sort(
    (a, b) =>
      Number(b.favorite) - Number(a.favorite) ||
      Number(b.online) - Number(a.online),
  );
  if (!devices.length) area.append(node("div", "正在寻找设备", "empty"));
  for (let d of devices) {
    let card = node(
      "div",
      undefined,
      "device" + (d.connected ? " connected" : ""),
    );
    let img = icon("laptop-minimal");
    img.className = "device-icon";
    let body = node("div", undefined, "device-body");
    body.append(
      node("strong", d.name),
      node("small", d.connected ? "已连接" : d.online ? "可连接" : "暂时离线"),
    );
    let b = button(
      d.connected ? "断开" : "连接",
      () =>
        action(d.connected ? "disconnect" : "connect", { address: d.address }),
      d.connected ? "primary" : "soft",
    );
    b.disabled = state.busy;
    card.append(
      img,
      body,
      b,
      button(
        d.favorite ? "已收藏" : "收藏",
        () => action("favorite", { address: d.address }),
        "soft",
        "star",
      ),
    );
    area.append(card);
  }
}
function requests() {
  let area = $("requests");
  const key = JSON.stringify(state.jobs);
  if (signature.jobs === key) return;
  signature.jobs = key;
  area.replaceChildren();
  let jobs = state.jobs.filter(
    (j) =>
      !["complete", "failed", "rejected", "cancelled", "expired"].includes(
        j.state,
      ),
  );
  if (!jobs.length) area.append(node("div", "暂无待处理申请", "empty"));
  for (let j of jobs) {
    let card = node("div", undefined, "card"),
      head = node("div", undefined, "card-head");
    head.append(node("h2", j.requester), node("span", j.state_text));
    card.append(
      head,
      node(
        "p",
        j.kind === "project"
          ? j.direction === "push"
            ? "对端内容将覆盖本机"
            : "对端申请取回本机内容"
          : "对端申请发送" + (j.kind === "single-file" ? "文件" : "文件夹"),
      ),
      node(
        "p",
        j.summary.copy +
          " 个文件 · " +
          human(j.summary.bytes) +
          (j.summary.delete ? " · 移除 " + j.summary.delete + " 项" : ""),
      ),
    );
    let actions = node("footer");
    card.append(node("p", j.name));
    actions.append(button("查看详情", () => incomingDetails(j)));
    if (j.state === "waiting") {
      actions.append(
        button("拒绝", () => action("reject", { id: j.id })),
        button(
          j.kind === "project" ? "批准" : "选择保存位置并接收",
          () =>
            confirm(
              "批准传输",
              j.summary.delete
                ? "将移除目标端多余内容"
                : "覆盖前会保留旧版本备份",
              () => action("approve", { id: j.id }),
            ),
          "primary",
        ),
      );
    }
    card.append(actions);
    area.append(card);
  }
}
function historyRows() {
  const jobs = $("history-jobs");
  jobs.replaceChildren();
  if (!state.jobs.length) jobs.append(node("div", "暂无传输记录", "empty"));
  for (let j of [...state.jobs].reverse()) {
    let row = node("div", undefined, "row"),
      body = node("div", undefined, "row-content");
    body.append(
      node("strong", j.requester + " · " + j.state_text),
      node("small", j.message),
    );
    row.append(body);
    jobs.append(row);
  }
  const area = $("backups");
  area.replaceChildren();
  if (!state.backups.length) area.append(node("div", "暂无备份", "empty"));
  for (let b of state.backups) {
    let row = node("div", undefined, "row"),
      body = node("div", undefined, "row-content");
    body.append(
      node("strong", b.root),
      node("small", new Date(b.time * 1000).toLocaleString() + " · " + b.state),
    );
    row.append(
      body,
      button("恢复", () =>
        confirm("恢复备份", "恢复到本次传输之前的状态", () =>
          action("restore", { id: b.id }),
        ),
      ),
    );
    area.append(row);
  }
}
function settings() {
  if (!settingsDirty) {
    $("setting-name").value = state.name;
    $("setting-code").value = state.code;
    $("parallel").value = String(state.parallel);
  }
  options(
    $("backup-project"),
    [
      { id: "", name: "所有项目" },
      ...state.projects.map((p) => ({
        id: p.id,
        name: p.name + " · " + p.path,
      })),
    ],
    "所有项目",
  );
  let area = $("settings-projects");
  area.replaceChildren();
  for (let p of state.projects) {
    let row = node("div", undefined, "row"),
      body = node("div", undefined, "row-content");
    body.append(node("strong", p.name), node("small", p.path));
    row.append(
      body,
      button("移除", () =>
        confirm("移除项目", p.name + "\n项目文件会保留", () =>
          action("remove-project", { id: p.id }),
        ),
      ),
    );
    area.append(row);
  }
  if (!state.projects.length) area.append(node("div", "暂无项目", "empty"));
  $("logs").textContent = state.logs
    .map((l) => l.time + "  " + l.text)
    .join("\n");
}
function render() {
  projects();
  $("device-name").textContent = state.name;
  $("connection").textContent = state.peer
    ? "已连接 · " + state.peer.name
    : "尚未连接";
  $("badge").textContent =
    state.jobs.filter((j) => j.state === "waiting").length || "";
  let busy = state.busy || state.receiving;
  for (let id of ["send-file", "send-folder"])
    $(id).disabled = busy || !state.peer;
  $("scan").disabled =
    busy ||
    !state.peer ||
    !$("local-project").value ||
    !$("remote-project").value;
  $("add-project").disabled = busy;
  for (let id of ["local-project", "remote-project", "mirror", "push", "pull"])
    $(id).disabled = busy || ($(id).tagName === "SELECT" && !$(id).value);
  devices("devices-send");
  devices("devices-sync");
  requests();
  if (page === "history") historyRows();
  if (page === "settings") settings();
  $("task").hidden = !busy && !state.error;
  let p = state.progress;
  $("task-message").textContent =
    state.error ||
    ({walk:'正在扫描目录',files:'正在检查文件',approval:'等待对端批准',backup:'正在备份旧文件',transfer:'正在传输并校验',verify:'正在校验文件',apply:'正在应用变更','apply-wait':'等待对端应用',request:'正在申请批准'}[p.phase] || state.message);
  if (p.total > 0) {
    $("progress").value = Math.max(0, Math.min(100, (p.done / p.total) * 100));
  } else if (busy) $("progress").removeAttribute("value");
  else $("progress").value = 0;
  const phase =
    {
      walk: "扫描目录",
      files: "检查文件",
      transfer: "传输",
      apply: "应用",
      request: "申请批准",
      approval: "等待对端批准",
      backup: "备份旧文件",
      verify: "校验文件",
      "apply-wait": "等待对端应用",
    }[p.phase] || "";
  $("progress-detail").textContent = [
    phase,
    p.total > 0
      ? p.phase === "transfer"
        ? human(p.done) + " / " + human(p.total)
        : p.done + " / " + p.total
      : p.done
        ? "已检查 " + p.done + " 项"
        : "",
    p.speed ? human(p.speed) + "/s" : "",
    p.path || "",
  ]
    .filter(Boolean)
    .join(" · ");
  $("cancel").hidden = !state.busy && !state.jobs.some(j=>['checking','approved','transferring','applying'].includes(j.state));
  if (state.preview && state.preview.id !== previewId) {
    previewId = state.preview.id;
    previewPage = 0;
    showPreview().catch((e) => toast(e.message));
  }
}
async function showPreview() {
  let preview = state.preview;
  if (!preview) return;
  let s = preview.summary;
  $("summary").textContent =
    s.copy +
    " 个文件写入 · " +
    s.mkdir +
    " 个文件夹 · " +
    human(s.bytes) +
    (s.delete ? " · 移除 " + s.delete + " 项" : "");
  $("confirm-delete").hidden = !s.delete;
  $("delete-ok").checked = false;
  $("request").disabled = !preview.count || !!s.delete;
  $("scope-controls").hidden = preview.kind !== "project";
  selectedPaths.clear();
  $("selected-count").textContent = "勾选文件或文件夹";
  await changes();
  if (!$("preview").open) $("preview").showModal();
}
async function changes() {
  let data = await api("/api/changes?page=" + previewPage);
  $("changes").replaceChildren();
  for (let a of data.actions) {
    let row = node("tr"),
      cell = node("td"),
      check = node("input");
    check.type = "checkbox";
    check.checked = selectedPaths.has(a.path);
    check.disabled = state.preview?.kind !== "project";
    check.setAttribute("aria-label", "选择 " + a.path);
    check.onchange = () => {
      if (check.checked) selectedPaths.add(a.path);
      else selectedPaths.delete(a.path);
      $("selected-count").textContent = "已选择 " + selectedPaths.size + " 项";
      $("request").disabled =
        !!selectedPaths.size ||
        !state.preview?.count ||
        ((state.preview?.summary.delete || 0) > 0 && !$("delete-ok").checked);
    };
    cell.append(check);
    row.append(
      cell,
      node("td", a.path),
      node(
        "td",
        {
          copy: a.before ? "覆盖" : "新增",
          mkdir: "新建文件夹",
          delete: "移除",
          scope: "文件夹",
        }[a.op],
      ),
      node("td", a.after?.kind === "file" ? human(a.after.size) : ""),
    );
    $("changes").append(row);
  }
  $("page-index").textContent =
    previewPage + 1 + " / " + Math.max(1, Math.ceil(data.total / 100));
  $("previous-page").disabled = previewPage === 0;
  $("next-page").disabled = (previewPage + 1) * 100 >= data.total;
}
async function poll() {
  if (polling) return;
  polling = true;
  try {
    state = await api("/api/state");
    render();
  } catch (e) {
    toast(e.message);
  } finally {
    polling = false;
  }
}
function syncValue() {
  return {
    kind: "project",
    project: $("local-project").value,
    remote: $("remote-project").value,
    direction,
    mirror: $("mirror").checked,
  };
}
document.querySelectorAll("[data-page]").forEach(
  (b) =>
    (b.onclick = () => {
      page = b.dataset.page;
      document
        .querySelectorAll(".page")
        .forEach((s) => (s.hidden = s.id !== page));
      document
        .querySelectorAll("[data-page]")
        .forEach((n) => n.classList.toggle("active", n === b));
      $("page-title").textContent = titles[page];
      if (state) render();
    }),
);
document.querySelector('[data-page="send"]').classList.add("active");
document
  .querySelectorAll("[data-close]")
  .forEach((b) => (b.onclick = () => $(b.dataset.close).close()));
$("send-file").onclick = () => action("prepare", { kind: "file" });
$("send-folder").onclick = () => action("prepare", { kind: "directory" });
$("add-project").onclick = () => action("add-project");
$("scan").onclick = () => action("prepare", syncValue());
$("connect").onclick = () => {
  $("manual").close();
  action("connect", { address: $("address").value });
};
$("cancel").onclick = () => action("cancel");
$("request").onclick = () => {
  $("preview").close();
  action("send", { id: previewId });
};
$("delete-ok").onchange = () =>
  ($("request").disabled = !!selectedPaths.size || !$("delete-ok").checked);
$("previous-page").onclick = () => {
  previewPage--;
  changes().catch((e) => toast(e.message));
};
$("next-page").onclick = () => {
  previewPage++;
  changes().catch((e) => toast(e.message));
};
$("local-project").onchange = () => {
  matchProject();
  render();
};
$("remote-project").onchange = () => render();
for (let d of ["push", "pull"])
  $(d).onclick = () => {
    direction = d;
    $(d).classList.add("active");
    $(d === "push" ? "pull" : "push").classList.remove("active");
  };
$("filter-scope").onclick = () => {
  if (!selectedPaths.size) {
    toast("请勾选文件或文件夹");
    return;
  }
  $("preview").close();
  action("prepare", {
    ...syncValue(),
    selections: [...selectedPaths],
    reuse_scan: true,
  });
};
for (let id of ["setting-name", "setting-code", "parallel"])
  $(id).oninput = () => (settingsDirty = true);
$("save-settings").onclick = async () => {
  await action("settings", {
    name: $("setting-name").value,
    code: $("setting-code").value,
    parallel: Number($("parallel").value),
  });
  settingsDirty = false;
};
$("show-code").onclick = () => {
  $("setting-code").type =
    $("setting-code").type === "password" ? "text" : "password";
  $("show-code").textContent =
    $("setting-code").type === "password" ? "显示" : "隐藏";
};
$("copy-code").onclick = () =>
  navigator.clipboard.writeText($("setting-code").value).then(
    () => toast("已复制"),
    () => toast("复制失败"),
  );
$("clear-backups").onclick = () =>
  confirm("清理备份", "清理后无法恢复旧版本", () =>
    action("clear-backups", { project: $("backup-project").value }),
  );
for (let i = 1; i <= 16; i++) {
  let o = node("option", i + " 个");
  o.value = String(i);
  $("parallel").append(o);
}
$("stop-web").onclick = () =>
  confirm("关闭网页版", "当前传输完成后再关闭", () => action("stop-web"));
if (token) {
  poll();
  setInterval(poll, 1200);
} else toast("请从软件设置中打开网页版");

let incomingJob = null,
  incomingPage = 0;
async function incomingDetails(job, page = 0) {
  try {
    incomingJob = job;
    incomingPage = page;
    const data = await api(
      "/api/incoming?id=" + encodeURIComponent(job.id) + "&page=" + page,
    );
    $("incoming-title").textContent = job.name + " · " + job.requester;
    $("incoming-changes").replaceChildren();
    for (const a of data.actions) {
      let row = node("tr");
      row.append(
        node("td", a.path),
        node(
          "td",
          {
            copy: a.before ? "覆盖" : "新增",
            mkdir: "新建文件夹",
            delete: "移除",
          }[a.op],
        ),
        node("td", a.after?.kind === "file" ? human(a.after.size) : ""),
      );
      $("incoming-changes").append(row);
    }
    $("incoming-index").textContent =
      page + 1 + " / " + Math.max(1, Math.ceil(data.total / 100));
    $("incoming-previous").disabled = page === 0;
    $("incoming-next").disabled = (page + 1) * 100 >= data.total;
    if (!$("incoming-detail").open) $("incoming-detail").showModal();
  } catch (e) {
    toast(e.message);
  }
}
$("incoming-previous").onclick = () =>
  incomingDetails(incomingJob, incomingPage - 1);
$("incoming-next").onclick = () =>
  incomingDetails(incomingJob, incomingPage + 1);
