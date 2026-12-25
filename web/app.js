/* Client history is authoritative; the browser keeps account-scoped drafts and a bounded cache. */
const $ = (id) => document.getElementById(id);
const basePath = new URL(".", location.href).pathname.replace(/\/$/, "");
const state = {
  register: false,
  mode: "web",
  agents: [],
  selected: null,
  peer: null,
  services: [],
  providers: {},
  roots: [],
  allowWrite: false,
  permissionMode: "",
  attachments: false,
  serviceId: null,
  sessions: [],
  session: null,
  entries: [],
  olderCursor: 0,
  pending: new Map(),
  submitting: new Set(),
  expanded: new Set(),
  listRevision: 0,
  readRevision: 0,
  listCursor: 0,
  listExtended: false,
};
let noticeTimer, searchTimer, drawerOpener, closeSayso;
function draftContext(sessionID=state.session?.id) { return [state.user?.id,state.selected?.id,state.serviceId,sessionID]; }
function saveCurrentDraft() {
  if(!state.session || !state.user || !state.selected || !state.serviceId)return;
  WorkspaceCache.write("draft",draftContext(),{text:$("prompt").value,attachments:window.chatAttachments?.snapshot() || []});
}
function restoreCurrentDraft() {
  const context=draftContext(), saved=WorkspaceCache.read("draft",context), pending=WorkspaceCache.read("pending",context);
  const draft=saved?.text || saved?.attachments?.length ? saved : pending || saved;
  $("prompt").value=draft?.text || "";
  window.chatAttachments?.restore(draft?.attachments || []);
}
function cacheCurrentSession() {if(state.session && state.user && state.selected)WorkspaceCache.history(draftContext(),state.session,state.entries)}
function reconcilePendingDraft() {
  const pending=WorkspaceCache.read("pending",draftContext());
  if(pending && state.entries.some(e=>e.role==="user" && e.turnId===pending.turnId)){
    WorkspaceCache.remove("pending",draftContext());
    const draft=WorkspaceCache.read("draft",draftContext());
    if(!draft?.text && !draft?.attachments?.length && $("prompt").value===pending.text){$("prompt").value="";window.chatAttachments?.restore([])}
  }
}
function updateSessionContext() {
  const project=service();if(!project)return;
  const target=$("selected-name");target.replaceChildren(document.createTextNode(`${state.selected?.name || "客户端"} · ${project.provider} · ${folderName(project.workspace)}`));
  if(state.session){const sessionID=state.session.id,id=node("code","Session "+sessionID,"session-id");id.title="会话 ID（点击复制）："+sessionID;id.tabIndex=0;id.setAttribute("role","button");id.onclick=async()=>{try{await navigator.clipboard.writeText(sessionID);notice("Session ID 已复制")}catch{notice(sessionID)}};id.onkeydown=e=>{if(e.key==="Enter"||e.key===" "){e.preventDefault();id.click()}};target.append(id)}
  if(state.historyLocal)target.append(node("span","本地缓存","cache-label"));
}
function notice(message) {
  $("notice").textContent = message;
  $("notice").hidden = false;
  clearTimeout(noticeTimer);
  noticeTimer = setTimeout(() => ($("notice").hidden = true), 8000);
}
window.onWorkspaceCacheError=()=>notice("浏览器存储暂不可用，草稿当前保留在本页；刷新前请复制保存。");
async function api(path, method = "GET", body) {
  const res = await fetch(basePath + path, {
    method,
    credentials: "same-origin",
    headers: body ? { "Content-Type": "application/json" } : {},
    body: body ? JSON.stringify(body) : undefined,
  });
  const data = await res.json();
  if (!res.ok) {
    if (res.status === 401 && !["/api/login", "/api/register"].includes(path))
      signedOut();
    throw Error(data.error || "请求失败");
  }
  return data;
}
function node(tag, text, className) {
  const el = document.createElement(tag);
  if (text !== undefined) el.textContent = text;
  if (className) el.className = className;
  return el;
}
function signedOut() {
  saveCurrentDraft();
  window.platformSignedOut?.();
  state.user = null;
  state.recent = null;
  state.sessionRoute = null;
  state.unreadClients = null;
  state.unreadProjects = null;
  state.completionReads = null;
  disconnect();
  if (closeSayso) {
    closeSayso();
    closeSayso = null;
  }
  $("sayso-root").hidden = true;
  $("app").hidden = true;
  $("auth").hidden = false;
  closeDrawers();
  for (const d of document.querySelectorAll("dialog[open]")) d.close();
}
async function signedIn() {
  state.user = await api("/api/me");
  $("account-name").textContent = state.user.username;
  window.platformSignedIn?.(state.user);
  $("auth").hidden = true;
  $("app").hidden = false;
  state.agents = WorkspaceCache.read("agents", [state.user.id]) || [];
  state.unreadClients = new Set(WorkspaceCache.read("unread-clients", [state.user.id]) || []);
  state.unreadProjects = new Map(WorkspaceCache.read("unread-projects", [state.user.id]) || []);
  renderDevices();
  const linked = linkedSessionRoute();
  const restored = linked && state.agents.some(agent => agent.id === linked.get("client"));
  if (restored) syncSessionRoute().catch(error => notice(error.message));
  await refresh();
  if (!restored && !state.sessionRoute) await syncSessionRoute();
}
async function refresh() {
  if ($("app").hidden) return;
  const account = state.user?.id;
  try {
    const revision = state.catalogRevision || 0;
    const agents = await api("/api/agents");
    const signature = rows => JSON.stringify(rows.map(a => [a.id,a.name,a.os,a.online,a.enrolled,a.services]));
    const changed = signature(agents) !== signature(state.agents);
    if (!account || state.user?.id !== account || $("app").hidden || revision !== (state.catalogRevision || 0)) return;
    state.agents = agents;
    WorkspaceCache.write("agents", [state.user.id], agents);
    if (changed) { renderDevices(); renderRecentSessions(); }
    const selected = agents.find(agent => agent.id === state.selected?.id);
    if (selected?.online && !state.peer) {
      connectDevice(selected).catch(error => {
        if (state.user?.id === account && state.selected?.id === selected.id) notice(error.message);
      });
    }
  } catch (e) {
    notice(e.message);
  }
}
function folderName(path) {
  return (
    path
      ?.replace(/[\\/]+$/, "")
      .split(/[\\/]/)
      .pop() ||
    path ||
    "项目"
  );
}
function service() {
  return state.services.find((s) => s.id === state.serviceId);
}
function isProjectArchived(agentId, project) {
  const catalog = state.agents.find(a => a.id === agentId)?.services?.find(s => s.id === project.id);
  return !!(catalog ? catalog.archivedAt : project.archivedAt);
}
function providerMeta(name) {
  if (name === "qoder") return { icon: "◇", label: "Qoder" };
  if (name === "agy") return { icon: "✦", label: "Antigravity" };
  return { icon: "◈", label: "Codex" };
}
function renderDevices() {
  window.renderHierarchy?.();
  $("device-count").textContent = state.agents.length;
  $("device-empty").hidden = state.agents.length > 0;
  const list = $("device-list"),
    fragment = document.createDocumentFragment();
  for (const a of state.agents) {
    const selected = state.selected?.id === a.id;
    const card = node(
      "details",
      undefined,
      "device-node" + (selected ? " selected" : ""),
    );
    card.open = state.expanded.has(a.id) || selected;
    card.ontoggle = () => {
      if (card.open) state.expanded.add(a.id);
      else state.expanded.delete(a.id);
    };
    const row = node("summary", undefined, "device-row");
    const os = ({windows:["windows","Windows"],darwin:["macos","macOS"],linux:["linux","Linux"]})[a.os] || ["windows","客户端"];
    const icon = node("img", undefined, "device-icon"); icon.src = `${basePath}/icons/${os[0]}.svg`; icon.alt = os[1]; icon.title = os[1];
    row.append(icon);
    if (state.unreadClients?.has(a.id)) row.append(unreadDot());
    row.append(node("span", a.name, "device-name"));
    const add = node("button", "＋", "device-add");
    add.title = "新增项目"; add.setAttribute("aria-label", `在 ${a.name} 新增项目`); add.disabled = !a.online;
    add.onclick = async e => { e.preventDefault(); e.stopPropagation(); try { await connectDevice(a); showService(); } catch (e) { notice(e.message); } };
    const status = node("span", undefined, "device-status" + (a.online ? "" : " offline"));
    status.title = a.online ? "在线" : "离线";
    status.append(node("span", undefined, "live-dot" + (a.online ? "" : " offline")), document.createTextNode(status.title));
    const menu = node("button", "⋯", "device-menu-button"); menu.title = "设备设置与修复";
    menu.setAttribute("aria-label", `${a.name} 的设备操作`); menu.setAttribute("aria-haspopup", "menu");
    menu.onclick = e => window.openDeviceMenu(e, a, menu);
    row.oncontextmenu = e => window.openDeviceMenu(e, a, menu);
    row.onkeydown = e => { if ((e.shiftKey && e.key === "F10") || e.key === "ContextMenu") window.openDeviceMenu(e, a, menu); };
    row.append(status, add, menu); card.append(row);
    const children = node("div", undefined, "device-children");
    window.appendAssistantButton?.(children, {scope:"client",clientId:a.id,name:a.name+" · 管家"}, a.online);
    const services = selected ? state.services : a.services || WorkspaceCache.read("client", [state.user?.id, a.id])?.services || [];
    for (const project of services) {
      if (project.scope || isProjectArchived(a.id, project)) continue;
      const button = node("button", undefined, "project-button" + (selected && state.serviceId === project.id ? " active" : ""));
      button.title = project.workspace;
      const meta = providerMeta(project.provider);
      const provider = node("span", meta.icon, "project-provider");
      provider.title = meta.label; provider.setAttribute("aria-label", provider.title);
      button.append(provider);
      if (state.unreadProjects?.get(a.id)?.includes(project.id)) button.append(unreadDot());
      button.append(node("span", project.name || folderName(project.workspace)));
      button.onclick = async () => { try { await openWorkspace(a, project.id); } catch (e) { notice(e.message); } };
      const projectRow = node("div", undefined, "project-row");
      const settings = node("button", "⚙", "project-settings");
      settings.title = "项目操作"; settings.setAttribute("aria-label", `${project.name} 的项目操作`);
      settings.onclick=e=>window.openProjectMenu(e,a,project,settings);
      projectRow.oncontextmenu=e=>window.openProjectMenu(e,a,project,settings);
      projectRow.append(button, settings);
      window.appendAssistantButton?.(projectRow, {scope:"project",clientId:a.id,projectId:project.id,name:project.name+" · 管家"}, a.online, true);
      children.append(projectRow);
    }
    card.append(children);
    fragment.append(card);
  }
  list.replaceChildren(fragment);
}
function connectionStatus(text, good = false) {
  $("connection-status").textContent = text;
  $("connection-status").className = "status" + (good ? "" : " neutral");
}
function setRunning() {
  const submitting = state.submitting.has(state.session?.id);
  const background = ["queued","running"].includes(state.session?.taskStatus);
  $("cancel-run").hidden = !(background && state.session?.taskId);
  $("send-run").disabled = submitting || background || !state.session || !service() || !state.peer || state.peer.connecting || state.permissionMode!=="full";
  $("new-session").disabled = !service() || !state.peer || state.peer.connecting || state.permissionMode!=="full";
  window.updateQueuedComposer?.();
}
function resetWorkspace() {
  saveCurrentDraft();
  state.historyLocal=false;
  state.mode = "web";
  state.serviceId = null;
  state.sessions = [];
  state.session = null;
  state.entries = [];
  $("prompt").value = "";
  state.listRevision++;
  state.readRevision++;
  state.listCursor = 0;
  renderSessions();
  renderChat();
  $("project-label").textContent = "先从左侧选择一个项目";
  $("selected-name").textContent =
    state.selected?.name || "连接设备，打开一个项目";
}
function disconnect(reason, preserveWorkspace = false) {
  saveCurrentDraft();
  cacheCurrentSession();
  closeDirectoryPicker();
  window.dispatchEvent(new Event("remote-agent-disconnected"));
  const peer = state.peer;
  state.peer = null;
  if (peer) {
    clearInterval(peer.ping);
    clearTimeout(peer.timeout);
    peer.reject?.(Error(reason || "连接已断开"));
    peer.ws.close();
  }
  for (const entry of state.pending.values()) {
    clearTimeout(entry.timer);
    entry.reject(Error(reason || "连接已断开"));
  }
  state.pending.clear();
  state.readRevision++;
  state.listRevision++;
  state.navigationRevision = (state.navigationRevision || 0) + 1;
  state.loadingSession = null;
  if (!preserveWorkspace) {
    state.selected = null;
    state.services = [];
    state.providers = {};
    state.permissionMode = ""; state.clientVersion = ""; state.attachments = false;
    state.roots = [];
    state.runSession = null;
    resetWorkspace();
    setRunning(null);
    renderDevices();
  } else {
    state.historyLocal = !!state.session;
    setRunning(state.running);
    updateSessionContext();
  }
  connectionStatus(reason || "未连接");
}
function rpc(type, fields = {}) {
  return new Promise((resolve, reject) => {
    const peer = state.peer;
    if (!peer || peer.ws.readyState !== WebSocket.OPEN) {
      reject(Error("设备尚未连接"));
      return;
    }
    const id = fields.id || crypto.randomUUID();
    const timer = setTimeout(() => {
      state.pending.delete(id);
      reject(Error("设备响应超时"));
    }, type === "channels.configure" ? 60000 : 20000);
    state.pending.set(id, { resolve, reject, timer, chunks: [], chunkSize: 0 });
    try {
      sendRequest(peer, { id, type, ...fields });
    } catch (e) {
      clearTimeout(timer);
      state.pending.delete(id);
      reject(e);
    }
  });
}
function refreshServices(data) {
  state.taskQueue = !!data.taskQueue;
  state.sessionManagement = !!data.sessionManagement;
  state.projectSettings = !!data.projectSettings;
  state.backgroundRuns = !!data.backgroundRuns;
  state.directorySearch = !!data.directorySearch;
  state.directoryCreate = !!data.directoryCreate;
  $("directory-create").hidden = !state.directoryCreate;
  state.sayso = !!data.sayso;
  state.services = data.services || [];
  state.providers = data.providers || {};
  state.roots = data.allowedRoots || [];
  state.allowWrite = !!data.allowWrite;
  state.permissionMode=data.permissionMode || "";
  state.clientVersion=data.clientVersion || "";
  state.attachments=!!data.attachments;
  if(state.user && state.selected && state.peer)WorkspaceCache.write("client",[state.user.id,state.selected.id],data);
  renderDevices();
}
function sendRequest(peer, request) {
  const message = JSON.stringify({ type: "request", request });
  if (new TextEncoder().encode(JSON.stringify(request)).length > 64 * 1024)
    throw Error("请求超过 64 KiB 上限");
  if (peer.ws.bufferedAmount > 1024 * 1024) throw Error("连接繁忙，请稍后重试");
  peer.ws.send(message);
}
function receiveEvent(msg) {
          const pending = state.pending.get(msg.id);
          if (pending && msg.type === "chunk") {
            const bytes = Uint8Array.from(atob(msg.data), (c) =>
              c.charCodeAt(0),
            );
            pending.chunkSize += bytes.length;
            if (pending.chunkSize > 32 * 1024 * 1024) {
              clearTimeout(pending.timer);
              state.pending.delete(msg.id);
              pending.reject(Error("设备响应过大"));
              return;
            }
            pending.chunks.push(bytes);
            clearTimeout(pending.timer);
            pending.timer = setTimeout(() => {
              state.pending.delete(msg.id);
              pending.reject(Error("设备响应超时"));
            }, 20000);
            return;
          }
          if (pending && (msg.type === "result" || msg.type === "error")) {
            clearTimeout(pending.timer);
            state.pending.delete(msg.id);
            if (msg.error) {
              pending.reject(
                Error(
                  msg.error === "unknown request type"
                    ? "请更新目标电脑上的 Agent，以支持这项功能"
                    : msg.error,
                ),
              );
            } else {
              try {
                pending.resolve(
                  msg.data?.chunked ? decodeChunks(pending) : msg.data,
                );
              } catch {
                pending.reject(Error("设备返回了无效的分片数据"));
              }
            }
            return;
          }
          // Task output belongs to the client's persisted history. The browser
          // only handles RPC replies here and polls the currently viewed session.
}
async function openWorkspace(agent, projectId, sessionId, recent = false) {
  if (closeSayso && !(await closeSayso())) return;
  const url = sessionURL(agent.id, projectId, sessionId, recent);
  if (url.href !== location.href) history.pushState(null, "", url);
  closeDrawers();
  const ready = syncSessionRoute(true);
  if (sessionId && state.selected?.id === agent.id && state.serviceId === projectId && state.session?.id === sessionId) {
    scrollChatToLatest();
    if (state.historyReady && state.session.lastCompletionAt) acknowledgeSessionCompletion(state.session);
  }
  return ready;
}
async function connectDevice(agent, selection = {}) {
  if (state.selected?.id === agent.id && state.peer) {
    const peer = state.peer;
    if (selection.projectId) await selectProject(selection.projectId, {localOnly:peer.connecting, sessionId:selection.sessionId});
    return peer.ready;
  }
  if (closeSayso && !(await closeSayso())) throw Error("请先保存 SaySo 录音");
  const sameClient = state.selected?.id === agent.id;
  const cached = WorkspaceCache.read("client", [state.user?.id, agent.id]);
  const saved = WorkspaceCache.read("client-selection", [state.user?.id, agent.id]);
  const projectId = selection.projectId || (sameClient && state.serviceId) || saved?.project;
  disconnect(undefined, true);
  const revision = state.navigationRevision;
  if (!sameClient) {
    state.serviceId = null; state.session = null; state.sessions = []; state.entries = [];
    $("prompt").value = "";
    window.chatAttachments?.restore([]);
  }
  state.selected = agent;
  state.expanded.add(agent.id);
  refreshServices(cached || {services:agent.services || []});
  const visible = s => !isProjectArchived(agent.id, s) || selection.projectId === s.id;
  const initialProject = state.services.find(s => s.id === projectId && visible(s)) || state.services.find(visible);
  if (initialProject) await selectProject(initialProject.id, {localOnly:true, sessionId:selection.sessionId || (!selection.projectId && sameClient ? state.session?.id : undefined)});
  else { resetWorkspace(); renderDevices(); }
  if (revision !== state.navigationRevision) return;
  if (!agent.online) {
    connectionStatus("离线 · 本地缓存");
    return cached;
  }
  connectionStatus("正在后台连接…");
  const ws = new WebSocket(
    `${location.protocol === "https:" ? "wss:" : "ws:"}//${location.host}${basePath}/api/agents/${agent.id}/connect`,
  );
  const peer = {ws, clientId:agent.id, connecting:true, lastPong:Date.now()};
  peer.ready = new Promise((resolve, reject) => { peer.resolve = resolve; peer.reject = reject; });
  state.peer = peer;
  setRunning(state.running);
  const fail = msg => {
    if (state.peer !== peer) return;
    notice(msg);
    disconnect(msg, true);
  };
  peer.timeout = setTimeout(() => fail("连接超时，已保留本地内容；点击项目可重连"), 20000);
  ws.onclose = () => fail("设备连接已断开，已保留本地内容");
  ws.onerror = () => fail("连接暂时不可用，已保留本地内容");
  ws.onopen = () => {
    peer.ping = setInterval(() => {
      if (Date.now() - peer.lastPong > 65000) { fail("设备连接超时，已保留本地内容"); return; }
      if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({type:"ping"}));
    }, 20000);
  };
  ws.onmessage = async event => {
    if (state.peer !== peer) return;
    try {
      const msg = JSON.parse(event.data);
      if (msg.type === "ready") {
        if (msg.transport !== "relay-v1") throw Error("请更新服务器和客户端");
        const data = await rpc("services.list");
        if (state.peer !== peer) return;
        clearTimeout(peer.timeout);
        refreshServices(data);
        peer.connecting = false;
        connectionStatus("已连接", true);
        updateSessionContext();
        setRunning(state.running);
        peer.resolve(data);
        peer.reject = null;
        const project = state.services.find(s => s.id === state.serviceId && visible(s)) || state.services.find(s => s.id === projectId && visible(s)) || state.services.find(visible);
        if (project) {
          if (project.id !== state.serviceId) await selectProject(project.id, {sessionId:selection.sessionId});
          else await refreshProjectView();
        } else resetWorkspace();
      } else if (msg.type === "event" && msg.event) receiveEvent(msg.event);
      else if (msg.type === "pong") peer.lastPong = Date.now();
      else if (msg.type === "error") fail(msg.error || "连接失败");
    } catch (error) {
      if (peer.connecting) fail(error.message);
      else if (state.peer === peer) notice(error.message);
    }
  };
  return peer.ready;
}
function latestWebSession(sessions = state.sessions) {
  return sessions.filter(s => (!s.kind || s.kind === "web") && !s.archivedAt && !s.deletedAt)
    .sort((a, b) => (b.updatedAt || 0) - (a.updatedAt || 0) || (b.createdAt || 0) - (a.createdAt || 0) || a.id.localeCompare(b.id))[0];
}
async function selectProject(id, {localOnly = false, sessionId} = {}) {
  if (!state.services.some(s => s.id === id)) throw Error("项目已被移除，请刷新设备");
  if (id === state.serviceId) {
    state.preferLatestWeb = !sessionId;
    const current = sessionId ? {id:sessionId} : latestWebSession();
    if (current && current.id !== state.session?.id) await loadSession(current, {localOnly, automatic:!sessionId, routed:!!sessionId});
    if (!localOnly && !sessionId) await refreshProjectView();
    return;
  }
  saveCurrentDraft();
  cacheCurrentSession();
  if (closeSayso && !(await closeSayso())) throw Error("请先保存 SaySo 录音");
  state.mode = "web";
  state.serviceId = id;
  state.session = null;
  state.entries = [];
  const scope = [state.user?.id, state.selected?.id, id];
  state.sessions = WorkspaceCache.read("sessions", scope) || [];
  state.listCursor = 0;
  state.listExtended = false;
  state.listRevision++;
  state.readRevision++;
  state.historyLocal = false;
  $("prompt").value = "";
  window.chatAttachments?.restore([]);
  $("session-search").value = "";
  const project = service();
  $("project-label").textContent = `${project.provider.toUpperCase()} / ${project.name}`;
  $("project-label").title = project.workspace;
  WorkspaceCache.write("client-selection", scope.slice(0, 2), {project:id});
  WorkspaceCache.write("selection", scope.slice(0, 1), {client:state.selected?.id, project:id});
  state.preferLatestWeb = !sessionId;
  const current = sessionId || latestWebSession()?.id;
  if (current) await loadSession(state.sessions.find(s => s.id === current) || {id:current}, {localOnly:true, automatic:!sessionId, routed:!!sessionId});
  else { renderSessions(); renderChat(); }
  renderDevices();
  setRunning(state.running);
  if (!localOnly) await refreshProjectView();
}
async function refreshProjectView() {
  const peer = state.peer, project = state.serviceId, revision = state.readRevision;
  if (!peer || peer.connecting || !project) return;
  const results = await Promise.allSettled([
    refreshSessions(),
    state.session ? loadSession(state.session, {refreshOnly:true}) : Promise.resolve(),
  ]);
  if (peer !== state.peer || project !== state.serviceId || revision !== state.readRevision) return;
  // IM rows precede Web rows on older clients. Continue only until the newest
  // Web row is available, keeping the cached view visible throughout.
  while (state.preferLatestWeb && !latestWebSession() && state.listCursor) {
    await refreshSessions(true);
    if (peer !== state.peer || project !== state.serviceId || revision !== state.readRevision) return;
  }
  const latest = latestWebSession();
  if (state.preferLatestWeb && latest && latest.id !== state.session?.id) await loadSession(latest, {automatic:true});
  const failed = results.find(result => result.status === "rejected");
  if (failed) throw failed.reason;
}
async function refreshSessions(more = false, quiet = false) {
  if (!state.serviceId) return;
  const cacheScope=[state.user?.id,state.selected?.id,state.serviceId];
  if (!more && !quiet && !state.sessions.length) {const cached=WorkspaceCache.read("sessions",cacheScope);if(cached){state.sessions=cached;renderSessions();}}
  if(!state.peer || state.peer.connecting)return;
  const revision = ++state.listRevision;
  const sid = state.serviceId, peer = state.peer, search = $("session-search").value.trim();
  const page = await rpc("sessions.list", {
    serviceId: sid,
    search,
    cursor: more ? state.listCursor : 0,
  });
  if (revision !== state.listRevision || sid !== state.serviceId || peer !== state.peer) return;
  const oldCursor = state.listCursor;
  const rows = more ? [...state.sessions,...page.sessions] : quiet ? [...page.sessions,...state.sessions.filter(s => !page.sessions.some(n => n.id === s.id))] : page.sessions;
  state.sessions = [...new Map(rows.map(s => [s.id,s])).values()];
  if (!search) WorkspaceCache.write("sessions",cacheScope,state.sessions);
  if (more) state.listExtended = true;
  else if (!quiet) state.listExtended = false;
  state.listCursor = quiet && state.listExtended ? oldCursor : page.nextCursor || 0;
  const current = page.sessions.find(row => row.id === state.session?.id);
  // Completion can arrive after the last output entry. Refresh the controls
  // from list metadata too, even when the history request is slow or fails.
  if (current && current.taskId === state.session.taskId &&
      ["queued", "running"].includes(state.session.taskStatus) &&
      ["done", "failed", "cancelled"].includes(current.taskStatus)) {
    state.session = {...state.session, taskStatus:current.taskStatus, taskError:current.taskError};
    cacheCurrentSession();
    if (current.taskStatus === "failed" && current.taskError) renderChat();
    else setRunning(state.running);
  }
  renderSessions();
}
let sessionSignature, sessionAgeTimer, olderSessionView;
const hiddenSessionAge = 7 * 24 * 60 * 60 * 1000;
function sessionLastMessageTime(session) {
  // New clients distinguish message activity from renames/restores. Older
  // clients expose only updatedAt; retain that compatibility until upgraded.
  const raw = session.lastMessageAt === undefined
    ? session.updatedAt || session.createdAt
    : session.lastMessageAt || session.createdAt;
  const value = typeof raw === "string" && !Number.isFinite(Number(raw)) ? Date.parse(raw) : Number(raw);
  return Number.isFinite(value) && value > 0 ? value : 0;
}
function renderSessions() {
  const search = $("session-search").value.trim(), now = Date.now();
  const sessions = state.sessions.filter(s => !s.archivedAt && !s.deletedAt);
  const older = new Set();
  let nextExpiry = Infinity;
  for (const session of sessions) {
    if (search || sessionCompletionUnread(session) || ["queued", "running"].includes(session.taskStatus) || session.queuedMessages?.some(message => ["queued", "paused", "editing"].includes(message.status))) continue;
    const last = sessionLastMessageTime(session);
    if (!last) continue;
    const expires = last + hiddenSessionAge;
    if (expires <= now) older.add(session.id);
    else nextExpiry = Math.min(nextExpiry, expires);
  }
  clearTimeout(sessionAgeTimer);
  // One local deadline also handles cached/offline lists without polling.
  if (Number.isFinite(nextExpiry)) sessionAgeTimer = setTimeout(renderSessions, Math.min(nextExpiry - now, 2147483647));
  $("conversation-count").textContent = sessions.length - older.size + (service() ? 1 : 0);
  $("more-sessions").hidden = !state.listCursor;
  $("conversation-empty").hidden = sessions.length > older.size;
  $("conversation-empty").textContent = state.serviceId
    ? $("session-search").value
      ? "没有找到匹配的会话。"
      : older.size ? "最近7天没有新消息，旧会话可在下方展开。" : "还没有会话。\n点击右上角 ＋ 开始。"
    : "连接设备，选择项目，\n从一个新会话开始。";
  const signature = JSON.stringify([state.selected?.id,state.serviceId,state.mode,state.session?.id,state.sessions,service()?.channel]);
  const visibilitySignature = JSON.stringify([signature, state.user?.id, search, [...older], sessions.filter(sessionCompletionUnread).map(session => session.id)]);
  if (visibilitySignature === sessionSignature) return;
  sessionSignature = visibilitySignature;
  const fragment = document.createDocumentFragment();
  if (service()) {
    const sayso = node("button", undefined, "conversation-card pinned" + (state.mode === "sayso" ? " active" : ""));
    sayso.append(node("strong", "♫ SaySo"), node("p", "置顶 · 讨论、录音与 Action"));
    sayso.onclick = () => openSayso().catch(e => notice(e.message)); fragment.append(sayso);
  }
  const scope = JSON.stringify([state.user?.id, state.selected?.id, state.serviceId]);
  if (olderSessionView?.scope !== scope) {
    const box = node("details", undefined, "older-sessions"), summary = node("summary"), list = node("div");
    box.append(summary, list); olderSessionView = {scope, box, summary, list};
  }
  olderSessionView.summary.textContent = `7天前的会话 · ${older.size}`;
  olderSessionView.list.replaceChildren();
  for (const s of [...state.sessions].sort((a,b)=>(b.kind==="im")-(a.kind==="im"))) {
    if (s.archivedAt || s.deletedAt) continue;
    const b = node(
      "button",
      undefined,
      "conversation-card" + (s.kind === "im" ? " im-session" : "") + (state.session?.id === s.id ? " active" : ""),
    );
    const title = sessionTitle(s);
    b.title = title;
    b.oncontextmenu = e => window.openSessionMenu?.(e, s, b);
    b.onkeydown = e => { if ((e.shiftKey && e.key === "F10") || e.key === "ContextMenu") window.openSessionMenu?.(e, s, b); };
    const heading = node("strong", title);
    if (sessionCompletionUnread(s)) heading.prepend(unreadDot());
    b.append(heading);
    const meta = node("p");
    meta.append(
      node(
        "span",
        new Date(s.updatedAt).toLocaleString("zh-CN", {
          month: "numeric",
          day: "numeric",
          hour: "2-digit",
          minute: "2-digit",
        }),
      ),
      node("span", ({queued:"排队中",running:"执行中",failed:"执行失败",cancelled:"已取消"})[s.taskStatus] || (s.kind === "im" ? s.channelChatType === "group" ? "群聊" : s.channelChatId ? "私聊" : "渠道历史" : "Web 会话")),
    );
    b.append(meta);
    b.onclick = () =>
      loadSession(s)
        .then(closeDrawers)
        .catch((e) => notice(e.message));
    (older.has(s.id) ? olderSessionView.list : fragment).append(b);
  }
  if (older.size) fragment.append(olderSessionView.box);
  $("conversation-list").replaceChildren(fragment);
  window.renderArchivedSessions?.($("conversation-list"));
}
async function loadSession(session, {localOnly = false, refreshOnly = false, automatic = false, routed = false} = {}) {
  if (closeSayso && !(await closeSayso())) return;
  state.mode = "web";
  const peer = state.peer, project = state.serviceId;
  if (!refreshOnly) {
    if (!automatic) state.preferLatestWeb = false;
    if (!routed && state.sessionRoute && state.selected && project) recordSessionRoute(session.id, automatic);
    saveCurrentDraft();
    cacheCurrentSession();
    const cached = WorkspaceCache.read("history", draftContext(session.id));
    const valid = cached?.session?.serviceId === project;
    state.historyLocal = !!valid;
    state.session = valid ? {...cached.session, ...session} : session;
    const preview = recentHistory(valid ? cached.entries : []);
    state.entries = preview.entries;
    state.olderCursor = preview.olderCursor;
    state.legacyHistory = valid ? [...cached.entries] : null;
    state.historyReady = false;
    state.loadingOlder = null;
    const scope = [state.user?.id, state.selected?.id, project];
    WorkspaceCache.write("project-selection", scope, {session:session.id});
    WorkspaceCache.write("selection", scope.slice(0, 1), {client:state.selected?.id, project, session:session.id});
    restoreCurrentDraft();
    renderSessions();
    renderChat();
    if (state.sessionRoute?.recent) renderRecentSessions();
    scrollChatToLatest();
  }
  const revision = refreshOnly ? state.readRevision : ++state.readRevision;
  setRunning(state.running);
  if (localOnly || !peer || peer.connecting) return;
  state.loadingSession = revision;
  try {
    const page = await readHistoryTurns(session.id, 0, () => revision === state.readRevision && peer === state.peer && project === state.serviceId && session.id === state.session?.id && state.mode !== "sayso");
    if (!page) return;
    const current = page.session, entries = page.entries;
    state.session = current;
    state.entries = entries.sort((a, b) => a.seq - b.seq);
    state.olderCursor = page.olderCursor;
    state.legacyHistory = page.legacy;
    state.historyReady = true;
    state.historyLocal = false;
    reconcilePendingDraft();
    cacheCurrentSession();
    setRunning(state.running);
    state.sessions = state.sessions.map(row => row.id === current.id ? current : row);
    renderSessions();
    renderChat();
    if (current.lastCompletionAt) acknowledgeSessionCompletion(current);
  } finally {
    if (state.loadingSession === revision) state.loadingSession = null;
  }
}
// Count user turns, preserving every chunk of each prompt and agent reply.
function recentHistory(entries, before = 0) {
  const rows = before ? entries.filter(entry => entry.seq < before) : entries;
  let start = rows.length, count = 0, userTurn;
  for (let i = rows.length - 1; i >= 0; i--) {
    const entry = rows[i];
    if (count === 2 && (entry.role !== "user" || entry.turnId !== userTurn)) break;
    if (entry.role === "user" && (count === 0 || entry.turnId !== userTurn)) {
      count++;
      userTurn = entry.turnId;
    }
    start = i;
  }
  return {entries:rows.slice(start), olderCursor:start ? rows[start]?.seq || 0 : 0};
}
async function readHistoryTurns(sessionId, before, isCurrent) {
  let cursor = 0, session, olderCursor = 0, historyEnd = before, supported, entries = [];
  do {
    const page = await rpc("sessions.get", {sessionId, cursor, turns:2, before:historyEnd});
    if (!isCurrent()) return null;
    if (page.session.serviceId !== state.serviceId) throw Error("会话不属于当前项目");
    if (supported === undefined) {
      supported = page.olderCursor !== undefined;
      olderCursor = page.olderCursor || 0;
      historyEnd = page.historyEnd || before;
    }
    session = page.session;
    entries.push(...page.entries);
    cursor = page.nextCursor || 0;
  } while (cursor);
  // Older clients only provide forward pages. Keep their transcript in memory
  // while applying the same two-turn display and load-more behavior.
  if (!supported) return {session, ...recentHistory(entries, before), legacy:entries};
  return {session, entries, olderCursor, legacy:null};
}
async function loadMoreHistory() {
  if (!state.olderCursor || state.loadingOlder || state.loadingSession === state.readRevision || (!state.legacyHistory && (!state.peer || state.peer.connecting))) return;
  const peer = state.peer, project = state.serviceId, session = state.session, revision = state.readRevision, before = state.olderCursor;
  const token = {};
  const isCurrent = () => state.peer === peer && state.serviceId === project && state.session?.id === session.id && state.readRevision === revision && state.mode !== "sayso";
  state.loadingOlder = token;
  renderChat();
  try {
    const page = state.legacyHistory ? recentHistory(state.legacyHistory, before) : await readHistoryTurns(session.id, before, isCurrent);
    if (!page || !isCurrent()) return;
    const scroll = $("chat-scroll"), anchor = $("messages").firstElementChild;
    const anchorTop = anchor?.getBoundingClientRect().top, top = scroll.scrollTop, height = scroll.scrollHeight;
    const seq = new Set(state.entries.map(entry => entry.seq));
    state.entries.unshift(...page.entries.filter(entry => !seq.has(entry.seq)));
    state.entries.sort((a, b) => a.seq - b.seq);
    state.olderCursor = page.olderCursor;
    cacheCurrentSession();
    renderChat();
    scroll.scrollTop = anchor ? scroll.scrollTop + anchor.getBoundingClientRect().top - anchorTop : top + scroll.scrollHeight - height;
    state.chatAtBottom = false;
  } catch (error) {
    if (isCurrent()) notice(error.message);
  } finally {
    if (state.loadingOlder === token) {
      state.loadingOlder = null;
      const button = $("load-more-history");
      button.disabled = !state.legacyHistory && (!state.peer || state.peer.connecting);
      button.textContent = "加载更多";
    }
  }
}
$("load-more-history").onclick = loadMoreHistory;
function scrollChatToLatest() {
  state.chatAtBottom = true;
  $("chat-scroll").scrollTop = $("chat-scroll").scrollHeight;
}
function sessionTitle(session) {
  if (session?.customTitle) return session.title;
  if (session?.kind !== "im") return session?.title || "新会话";
  const configured = service()?.channel;
  const channel = configured?.name || ({feishu:"飞书",dingtalk:"钉钉"})[session.channelName] || session.channelName || (session.channelProvider === "dingtalk" ? "钉钉" : "飞书");
  const peer = session.channelPeerName;
  if (peer && peer !== session.channelChatId && !/^(?:oc_|ou_|on_|cid)[A-Za-z0-9_-]+$/.test(peer)) return channel + " · " + peer;
  return channel + " · " + (session.channelChatType === "group" ? "群聊" : session.channelChatType === "user" ? "私聊" : "旧渠道历史");
}
function mergeEntries(entries) {
  const seq = new Set(state.entries.map((e) => e.seq));
  state.entries.push(...entries.filter((e) => !seq.has(e.seq)));
  state.entries.sort((a, b) => a.seq - b.seq);
  reconcilePendingDraft(); cacheCurrentSession();
  renderChat();
}
function toolInvocation(text) {
  // Older histories contain command output split across entries. Keep only
  // invocation lines; continuation chunks can contain entire skill files.
  return text.startsWith("$ ") || text.startsWith("工具调用：") ? text.split("\n", 1)[0].slice(0, 1200) + "\n" : "";
}
function codexFailureFromStderr(stderr) {
  const parse = text => {
    try { return JSON.parse(text); } catch { return null; }
  };
  const describe = text => {
    const message = text.trim().replace(/\b(?:Bearer|Basic)\s+[a-z0-9+/_=.-]{8,}|\b(?:sk-|ra_codex_)[a-z0-9_-]{12,}/gi, "[凭据已隐藏]");
    return message.length > 1800 ? message.slice(0, 1800) + "…" : message;
  };
  let lastError = "", failedTurn = "", cliError = "";
  for (const line of stderr.split("\n")) {
    const plain = /^\s*error:\s*(.+)/i.exec(line);
    if (plain) cliError = describe(plain[1]);
    if (!line.trimStart().startsWith("{")) continue;
    const frame = parse(line);
    if (frame?.type !== "turn.failed" && frame?.type !== "error") continue;
    const error = frame.error ?? frame;
    if (typeof error.message !== "string") continue;
    const rawMessage = error.message.trim();
    // Older Codex versions put the HTTP error object inside a JSON string.
    const wrapped = rawMessage.startsWith("{");
    const upstream = wrapped ? parse(rawMessage) : null;
    const details = wrapped ? upstream?.error : error;
    if (typeof details?.message !== "string") continue;
    const message = describe(details.message);
    if (!message) continue;
    const status = [upstream?.status, details.status, frame.status].find(value => Number.isInteger(value) && value >= 400 && value < 600);
    const code = typeof details.code === "string" && /^[a-z0-9_.-]{1,80}$/i.test(details.code) ? details.code : "";
    const heading = [status && `HTTP ${status}`, code].filter(Boolean).join(" · ");
    const text = [heading, message].filter(Boolean).join("\n");
    if (frame.type === "turn.failed") failedTurn = text;
    else lastError = text;
  }
  return failedTurn || lastError || cliError;
}
function agyFailureFromStderr(stderr) {
  const clean = text => {
    const message = text.trim().replace(/\b(?:Bearer|Basic)\s+[a-z0-9+/_=.-]{8,}|\b(?:sk-|ra_codex_|AIza)[a-z0-9_-]{12,}/gi, "[凭据已隐藏]");
    return message.length > 1800 ? message.slice(0, 1800) + "…" : message;
  };
  let lastLine = "", explicitError = "";
  for (const raw of stderr.split("\n")) {
    const line = raw.trim();
    if (!line) continue;
    const match = /^(?:error|fatal):\s*(.+)/i.exec(line);
    if (match) explicitError = clean(match[1]);
    lastLine = clean(line);
  }
  return explicitError || lastLine;
}
function turnTimingText(timing) {
  if (!timing?.completedAt) return "";
  const completed = new Date(timing.completedAt).toLocaleString("zh-CN", {
    year:"numeric", month:"2-digit", day:"2-digit", hour:"2-digit", minute:"2-digit", second:"2-digit", hourCycle:"h23",
  });
  let text = "完成于 " + completed;
  if (timing.startedAt && timing.completedAt >= timing.startedAt) {
    const seconds = Math.floor((timing.completedAt - timing.startedAt) / 1000);
    const hours = Math.floor(seconds / 3600), minutes = Math.floor(seconds % 3600 / 60);
    const duration = (hours ? hours + "小时" : "") + (minutes ? minutes + "分" : "") + (seconds % 60 || !hours && !minutes ? seconds % 60 + "秒" : "");
    text += " · 总耗时 " + duration;
  }
  return text;
}
function renderChat() {
  setRunning(state.running);
  updateSessionContext();
  const moreHistory = $("load-more-history");
  moreHistory.hidden = !state.session || !state.olderCursor;
  moreHistory.disabled = !!state.loadingOlder || (!state.legacyHistory && (!state.peer || state.peer.connecting));
  moreHistory.textContent = state.loadingOlder ? "加载中…" : "加载更多";
  $("send-run").textContent = state.session?.kind === "im" ? "发送到渠道 ↗" : state.taskQueue && ["queued", "running"].includes(state.session?.taskStatus) ? "排队 ↗" : "发送 ↗";
  $("prompt").placeholder = state.session?.kind === "im" ? "向这个项目的 IM 渠道发送消息…" : "输入你的想法，交给项目的执行器…";
  $("sayso-root").hidden = state.mode !== "sayso";
  if (state.mode === "sayso") {
    $("session-empty").hidden = true; $("session-body").hidden = true; $("chat-title").textContent = "SaySo · " + (service()?.name || "讨论"); return;
  }
  $("session-empty").hidden = !!state.session;
  $("session-body").hidden = !state.session;
  $("run-form").hidden = !state.session;
  $("chat-title").textContent =
    state.session ? sessionTitle(state.session) : (service() ? service().name : "开始你的下一件事");
  $("policy").textContent = !state.peer ? "离线草稿 · 连接后可发送" : state.permissionMode!=="full" ? "客户端待更新，尚未确认完整授权" : state.session?.kind === "im" ? "发送到此渠道会话" : "完整授权 · 在你的电脑执行";
  $("policy").title = "客户端版本："+(state.clientVersion||"旧客户端未上报");
  $("fix-client").hidden = state.permissionMode==="full";
  $("add-attachment").disabled = !state.peer || !state.attachments || state.session?.kind==="im";
  $("chat-hint").hidden = state.entries.length > 0 || !!(state.taskQueue && (state.session?.queuedMessages?.length || ["queued", "running"].includes(state.session?.taskStatus)));
  const container = $("messages"), scroll = $("chat-scroll"),
    atBottom =
      scroll.scrollHeight - scroll.scrollTop - scroll.clientHeight <
      90;
  if (!state.session) {
    container.replaceChildren();
    return;
  }
  const groups = [], timings = new Map();
  const activeProvider = state.session.provider || service()?.provider;
  const turnStderr = activeProvider === "codex" || activeProvider === "agy" ? new Map() : null;
  for (const e of state.entries) {
    // Use persisted timestamps so each turn keeps its own completion metadata
    // through polling, pagination and cached-history reloads.
    if (e.turnId && Number.isFinite(e.createdAt) && e.createdAt > 0 && !Number.isNaN(new Date(e.createdAt).getTime())) {
      const timing = timings.get(e.turnId) || {};
      if (e.role === "user") timing.startedAt = Math.min(timing.startedAt || e.createdAt, e.createdAt);
      if (e.role === "system" && ["done", "error"].includes(e.kind)) timing.completedAt = Math.max(timing.completedAt || 0, e.createdAt);
      timings.set(e.turnId, timing);
    }
    if (e.kind === "done") continue;
    if (e.kind === "report" && e.report) {
      groups.push({key:`report/${e.report.id}`,role:"assistant",kind:"report",text:e.text,tools:"",report:e.report});
      continue;
    }
    if (turnStderr && e.role === "system" && e.kind === "stderr" && e.turnId) {
      const tail = (turnStderr.get(e.turnId) || "") + e.text;
      turnStderr.set(e.turnId, tail.slice(-128 * 1024));
      continue;
    }
    if (e.role === "system" && !["tool", "error"].includes(e.kind)) continue;
    const tool = e.role === "system" && e.kind === "tool";
    const text = tool ? toolInvocation(e.text) : e.text;
    if (tool && !text) continue;
    const role = tool ? "assistant" : e.role;
    const kind = role === "assistant" ? "stdout" : e.kind;
    const key = `${e.turnId}/${role}/${kind}`;
    let g = groups.find((g) => g.key === key);
    if (!g) {
      g = { key, role, text: "", tools: "", turnId: e.turnId, kind };
      groups.push(g);
    }
    if (tool) g.tools += text;
    else g.text += text;
  }
  const {taskId, taskStatus, taskError} = state.session;
  if (taskStatus === "failed" && taskId && taskError?.trim()) {
    const key = `${taskId}/system/error`;
    if (!groups.some(g => g.key === key)) {
      groups.push({key, role:"system", kind:"error", text:taskError, tools:"", turnId:taskId});
    }
  }
  const existing = new Map(
    [...container.children].map((el) => [el.dataset.key, el]),
  );
  const keep = new Set();
  for (const g of groups) {
    if (g.role === "system" && g.kind === "error" && /^exit status (?:-?\d+|0x[\da-f]+)$/i.test(g.text.trim())) {
      const stderr = turnStderr?.get(g.turnId);
      if (stderr) g.text = (activeProvider === "agy" ? agyFailureFromStderr(stderr) : codexFailureFromStderr(stderr)) || g.text;
    }
    if (!g.text.trim() && !g.tools.trim()) continue;
    keep.add(g.key);
    let el = existing.get(g.key);
    if (g.kind === "report" && window.renderWorkReport) {
      el = window.renderWorkReport(g.report, el);
      el.dataset.key = g.key;
      container.append(el);
      continue;
    }
    if (!el) {
      el = node(
        g.role === "system" ? "details" : "article",
        undefined,
        "message " + g.role + (g.kind === "error" ? " run-error" : ""),
      );
      el.dataset.key = g.key;
      const label =
        g.role === "user"
          ? "你"
          : g.role === "assistant"
            ? service()?.provider.toUpperCase() || "AGENT"
            : g.kind === "error"
              ? g.text.includes("任务执行超时") ? "运行超时" : "运行错误"
              : "运行详情";
      const header = node(g.role === "system" ? "summary" : "div", label, "message-label");
      el.append(header);
      if (g.role === "assistant") {
        const toggle = node("button", "运行详情", "run-details-toggle");
        const details = node("div", "", "run-details");
        details.id = `run-details-${state.session.id}-${g.turnId}`;
        details.hidden = true;
        toggle.type = "button";
        toggle.setAttribute("aria-controls", details.id);
        toggle.setAttribute("aria-expanded", "false");
        toggle.onclick = () => {
          details.hidden = !details.hidden;
          toggle.setAttribute("aria-expanded", String(!details.hidden));
        };
        const timing = node("span", "", "run-timing");
        timing.hidden = true;
        timing.title = "从本轮消息提交到结束，包含排队时间";
        header.append(toggle, timing);
        el.append(details);
      }
      el.append(node("div", "", "message-text"));
      if (g.kind === "error") el.open = true;
    }
    // Cached output may arrive before the earlier, IM-created user entry.
    // Move existing nodes as well as new nodes into authoritative seq order.
    container.append(el);
    const text = el.querySelector(".message-text");
    if (g.role === "assistant") {
      const toggle = el.querySelector(".run-details-toggle"), details = el.querySelector(".run-details");
      toggle.hidden = !g.tools.trim();
      details.textContent = g.tools.trimEnd();
      const timing = el.querySelector(".run-timing");
      timing.textContent = turnTimingText(timings.get(g.turnId));
      timing.hidden = !timing.textContent;
      renderMarkdown(text, g.text, {clientId:state.selected?.id, projectId:state.serviceId});
    }
    else text.textContent = g.text;
    window.chatAttachments?.renderHistory(el, state.entries.filter(e=>e.turnId===g.turnId && e.role===g.role).flatMap(e=>e.attachments || []));
  }
  for (const [key, el] of existing) if (!keep.has(key)) el.remove();
  state.chatAtBottom = atBottom;
  if (atBottom) scrollChatToLatest();
}

$("chat-scroll").addEventListener("scroll", () => {
  const scroll = $("chat-scroll");
  state.chatAtBottom = scroll.scrollHeight - scroll.scrollTop - scroll.clientHeight < 90;
}, {passive:true});
new ResizeObserver(() => {
  if (state.chatAtBottom && state.session && state.mode !== "sayso") scrollChatToLatest();
}).observe($("messages"));

function initPaneResizers() {
  const app = $("app"),
    panes = [$("devices-pane"), $("conversations-pane"), $("chat-pane")],
    resizers = [$("devices-resizer"), $("conversations-resizer")],
    properties = ["--devices-width", "--conversations-width", "--chat-width"],
    defaults = [0.1575, 0.1725, 0.67],
    storageKey = `remote-agent:column-widths:${basePath || "/"}`;
  let ratios = [...defaults],
    drag = null;
  try {
    const saved = JSON.parse(localStorage.getItem(storageKey));
    if (
      Array.isArray(saved) &&
      saved.length === 3 &&
      saved.every(
        (value) => Number.isFinite(value) && value > 0 && value < 1,
      ) &&
      Math.abs(saved.reduce((sum, value) => sum + value, 0) - 1) < 0.001
    )
      ratios = saved.map(
        (value) => value / saved.reduce((sum, item) => sum + item, 0),
      );
  } catch {}

  function save() {
    try {
      localStorage.setItem(storageKey, JSON.stringify(ratios));
    } catch {}
  }
  function availableWidth() {
    return (
      app.clientWidth - resizers.reduce((sum, el) => sum + el.offsetWidth, 0)
    );
  }
  function minimums(width) {
    const scale = Math.min(1, width / 660);
    return [180, 180, 300].map((value) => value * scale);
  }
  function render() {
    if (app.hidden || innerWidth <= 760) return;
    const width = availableWidth();
    if (width <= 0) return;
    const mins = minimums(width),
      desired = ratios.map((ratio) => ratio * width),
      deficit = desired.reduce(
        (sum, value, i) => sum + Math.max(0, mins[i] - value),
        0,
      ),
      excess = desired.reduce(
        (sum, value, i) => sum + Math.max(0, value - mins[i]),
        0,
      ),
      widths = desired.map((value, i) =>
        value < mins[i]
          ? mins[i]
          : value - (excess ? (deficit * (value - mins[i])) / excess : 0),
      );
    widths.forEach((value, i) =>
      app.style.setProperty(properties[i], `${value}px`),
    );
    resizers.forEach((el, i) => {
      el.setAttribute("aria-valuemin", Math.round((100 * mins[i]) / width));
      el.setAttribute(
        "aria-valuemax",
        Math.round((100 * (widths[i] + widths[i + 1] - mins[i + 1])) / width),
      );
      el.setAttribute("aria-valuenow", Math.round((100 * widths[i]) / width));
      el.setAttribute("aria-valuetext", `${Math.round(widths[i])} 像素`);
    });
  }
  function resize(index, start, delta) {
    const width = start.reduce((sum, value) => sum + value, 0),
      mins = minimums(width),
      pair = start[index] + start[index + 1],
      next = [...start];
    next[index] = Math.max(
      mins[index],
      Math.min(pair - mins[index + 1], start[index] + delta),
    );
    next[index + 1] = pair - next[index];
    ratios = next.map((value) => value / width);
    render();
  }
  function finishDrag() {
    if (!drag) return;
    const { el, pointerId } = drag;
    drag = null;
    el.classList.remove("resizing");
    document.body.classList.remove("resizing-panes");
    if (el.hasPointerCapture(pointerId)) el.releasePointerCapture(pointerId);
    save();
  }
  resizers.forEach((el, index) => {
    el.addEventListener("pointerdown", (event) => {
      if (event.button !== 0 || !event.isPrimary || drag || innerWidth <= 760)
        return;
      event.preventDefault();
      el.focus({ preventScroll: true });
      drag = {
        el,
        pointerId: event.pointerId,
        x: event.clientX,
        widths: panes.map((pane) => pane.getBoundingClientRect().width),
      };
      el.setPointerCapture(event.pointerId);
      el.classList.add("resizing");
      document.body.classList.add("resizing-panes");
    });
    el.addEventListener("pointermove", (event) => {
      if (drag?.el === el && drag.pointerId === event.pointerId)
        resize(index, drag.widths, event.clientX - drag.x);
    });
    for (const type of ["pointerup", "pointercancel", "lostpointercapture"])
      el.addEventListener(type, (event) => {
        if (drag?.el === el && drag.pointerId === event.pointerId) finishDrag();
      });
    el.addEventListener("keydown", (event) => {
      if (
        !["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key) ||
        drag
      )
        return;
      event.preventDefault();
      const delta =
        event.key === "Home"
          ? -Infinity
          : event.key === "End"
            ? Infinity
            : (event.key === "ArrowLeft" ? -1 : 1) * (event.shiftKey ? 48 : 16);
      resize(
        index,
        panes.map((pane) => pane.getBoundingClientRect().width),
        delta,
      );
      save();
    });
    el.addEventListener("dblclick", () => {
      ratios = [...defaults];
      render();
      save();
    });
  });
  new ResizeObserver(() => {
    finishDrag();
    render();
  }).observe(app);
  window.addEventListener("blur", finishDrag);
  render();
}
initPaneResizers();

function closeDrawers() {
  for (const p of [$("devices-pane"), $("conversations-pane")]) {
    p.classList.remove("drawer-open");
    p.removeAttribute("aria-modal");
    p.removeAttribute("role");
  }
  $("drawer-backdrop").hidden = true;
  $("open-devices").setAttribute("aria-expanded", "false");
  $("open-conversations").setAttribute("aria-expanded", "false");
  if (drawerOpener) {
    drawerOpener.focus();
    drawerOpener = null;
  }
}
function openDrawer(id, opener) {
  closeDrawers();
  drawerOpener = opener;
  const pane = $(id);
  pane.classList.add("drawer-open");
  pane.setAttribute("role", "dialog");
  pane.setAttribute("aria-modal", "true");
  $("drawer-backdrop").hidden = false;
  opener.setAttribute("aria-expanded", "true");
  pane.querySelector(".close-drawer").focus();
}
$("open-devices").onclick = () => openDrawer("devices-pane", $("open-devices"));
$("recent-devices").onclick = () => openDrawer("devices-pane", $("recent-devices"));
$("recent-nav").onclick = $("recent-back").onclick = () => openRecentHome().catch(error => notice(error.message));
$("refresh-recent").onclick = () => refreshRecentSessions();
$("open-conversations").onclick = () =>
  openDrawer("conversations-pane", $("open-conversations"));
$("drawer-backdrop").onclick = closeDrawers;
for (const b of document.querySelectorAll(".close-drawer"))
  b.onclick = closeDrawers;
document.addEventListener("keydown", (e) => {
  const pane = document.querySelector(".drawer-open");
  if (!pane) return;
  if (e.key === "Escape") {
    closeDrawers();
    return;
  }
  if (e.key === "Tab") {
    const targets = [...pane.querySelectorAll("a,button,input,summary")].filter(
      (el) => !el.disabled && el.getClientRects().length,
    );
    const first = targets[0],
      last = targets.at(-1);
    if (e.shiftKey && document.activeElement === first) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && document.activeElement === last) {
      e.preventDefault();
      first.focus();
    }
  }
});
window.addEventListener("resize", () => {
  if (innerWidth > 760) closeDrawers();
});
$("session-search").oninput = () => {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(
    () => refreshSessions().catch((e) => notice(e.message)),
    200,
  );
};
$("more-sessions").onclick = () =>
  refreshSessions(true).catch((e) => notice(e.message));
function codexInstallCommand(action, server = location.origin + basePath) {
  server = server.replace(/\/+$/, "");
  const command = "remote-agent codex " + action;
  return server === "https://codex.sunny-string.cn/agents" ? command : command + " --server " + server;
}
function showProviderSetup(provider = "codex") {
  const codex = provider === "codex";
  const agy = provider === "agy";
  $("provider-setup-title").textContent = codex ? "安装 Codex 环境" : agy ? "安装 Antigravity CLI (agy)" : "安装 Qoder CLI";
  $("provider-setup-target").textContent = "请在目标客户端「" + (state.selected?.name || "当前设备") + "」所属用户的终端执行，不是在服务器或当前浏览器所在电脑上执行。";
  $("provider-setup-codex").hidden = !codex;
  $("provider-setup-qoder").hidden = codex || agy;
  $("provider-setup-agy").hidden = !agy;
  $("provider-setup-command").value = "remote-agent codex setup";
  $("provider-setup-install").textContent = codexInstallCommand("install");
  $("provider-setup-dialog").showModal();
}
async function createWebSession() {
  const provider = service()?.provider;
  if (!provider) return;
  if (!state.providers[provider]?.available) {
    showProviderSetup(provider);
    return;
  }
  try {
    const s = await rpc("sessions.create", { serviceId: state.serviceId });
    await refreshSessions();
    await loadSession(s);
    closeDrawers();
    $("prompt").focus();
  } catch (e) {
    notice(e.message);
  }
}
$("new-session").onclick = createWebSession;
$("provider-install-guide").onclick = () => showProviderSetup("codex");
function showService() {
  const select = $("provider-select");
  select.replaceChildren();
  for (const name of ["codex", "qoder", "agy"]) {
    const p = state.providers[name],
      o = new Option(
        name + (p?.available ? " · 已检测到" : " · 未安装（可选）"),
        name,
      );
    o.disabled = !p?.available;
    select.append(o);
  }
  select.selectedIndex = [...select.options].findIndex((o) => !o.disabled);
  $("provider-info").textContent =
    select.selectedIndex < 0
      ? "设备连接正常，但尚未检测到可用的 CLI。请先按下方步骤安装 Codex，或安装并登录 Qoder / Antigravity (agy) CLI。"
      : "选择本次需要的 Agent，其他无需安装。";
  $("provider-install-help").hidden = !!state.providers.codex?.available;
  $("roots-info").textContent = "允许的根目录：" + state.roots.join("、");
  $("service-submit").disabled = select.selectedIndex < 0;
  $("service-dialog").showModal();
  closeDirectoryPicker();
  $("directory-status").textContent = state.directorySearch
    ? "输入目录名搜索，或输入路径补全；也可以直接填写绝对路径。"
    : "这台设备的 Agent 尚不支持目录搜索，可先填写绝对路径，或更新 Agent。";
}

$("auth-form").onsubmit = async (e) => {
  e.preventDefault();
  const button = $("auth-submit");
  button.disabled = true;
  try {
    const data = Object.fromEntries(new FormData(e.target));
    await api("/api/login", "POST", data);
    $("account-name").textContent = data.username;
    e.target.elements.password.value = "";
    await signedIn();
  } catch (err) {
    notice(err.message);
  } finally {
    button.disabled = false;
  }
};
$("logout").onclick = async () => {
  disconnect();
  try {
    await api("/api/logout", "POST", {});
    signedOut();
  } catch (e) {
    notice(e.message);
  }
};
$("refresh").onclick = refresh;
function showEnroll() {
  $("enroll-title").textContent = "添加一台设备";
  $("enroll-form").reset();
  $("enroll-form").hidden = false;
  $("install-result").hidden = true;
  $("repair-steps").hidden = true;
  $("install-command").value = "";
  $("repair-project-info").hidden=true;
  $("enroll-dialog").showModal();
}
$("new-agent").onclick = showEnroll;
$("empty-add").onclick = showEnroll;
function showInstallCommands(result) {
  if (result.repair) $("enroll-title").textContent = "修复设备绑定";
  $("repair-steps").hidden = !result.repair;
  const os=result.agent?.os, name=({windows:"Windows",darwin:"macOS",linux:"Linux"})[os];
  if(!name)throw Error("这台客户端尚未选择操作系统，请先在设置中选择");
  $("enroll-os-badge").textContent=name+" · 系统类型已固定";
  $("install-command").value=({windows:result.windows,darwin:result.macos,linux:result.linux})[os];
  $("install-command-label").firstChild.textContent=({windows:"在新 PowerShell 中执行",darwin:"在这台 Mac 的终端执行",linux:"在这台 Linux 的终端执行"})[os];
  $("install-guide").textContent=({windows:"首次安装对应架构的 MSI。安装自更新框架后，运行 remote-agent update 更新业务程序，无需重复 MSI 安装或管理员授权；绑定和本机数据保留。",darwin:"下方命令会安装或更新客户端，并配置登录后自动启动。",linux:"下方命令会安装或更新客户端，并配置 systemd 用户服务。"})[os];
  $("enroll-msi-downloads").hidden=os!=="windows";
  $("binding-step-title").textContent=result.repair?"2. 修复本机绑定与服务":"2. 绑定这台设备";
  $("repair-log-path").textContent=os==="windows"?"运行日志：%USERPROFILE%\\.remote-agent\\agent.log；管理员配置日志：同目录 service-setup.log。":"运行日志：~/.remote-agent/agent.log。";
  $("repair-permission-note").hidden=os!=="windows";
  $("repair-recovery").hidden=!result.existingBinding;
  const downloadStamp = Date.now();
  $("enroll-msi-x64").href = result.windowsMsi + "?v=" + downloadStamp;
  $("enroll-msi-arm64").href = result.windowsArm64Msi + "?v=" + downloadStamp;
  $("enroll-command-note").textContent = result.rebind || result.recovery
    ? "恢复凭证 · 15 分钟有效 · 在这台设备执行，保留数据与设备身份；成功后旧凭证失效。"
    : result.existingBinding
    ? "在原设备执行，复用本地绑定并修复后台服务；保留项目、会话和录音。若本地配置丢失，请先恢复备份，勿创建重复设备。"
    : "一次性设备绑定凭证 · 15 分钟有效 · 请勿分享";
  $("enroll-form").hidden = true;
  $("install-result").hidden = false;
  window.renderDeviceBindingCode?.(result);
}
$("enroll-form").onsubmit = async (e) => {
  e.preventDefault();
  const button = e.target.querySelector("button");
  button.disabled = true;
  try {
    const result = await api(
      "/api/agents",
      "POST",
      Object.fromEntries(new FormData(e.target)),
    );
    showInstallCommands(result);
    await refresh();
  } catch (err) {
    notice(err.message);
  } finally {
    button.disabled = false;
  }
};
for (const button of document.querySelectorAll(".close-dialog"))
  button.onclick = () => button.closest("dialog").close();
$("enroll-dialog").addEventListener("close", () => {
  $("install-command").value = "";
});
for (const button of document.querySelectorAll(".copy"))
  button.onclick = async () => {
    try {
      await navigator.clipboard.writeText($(button.dataset.copy).value);
      notice("已复制命令");
    } catch {
      $(button.dataset.copy).select();
      notice("请按 Ctrl / ⌘ + C 复制");
    }
  };

$("service-form").onsubmit = async (e) => {
  e.preventDefault();
  const button = $("service-submit");
  button.disabled = true;
  try {
    const s = await rpc("services.add", {
      service: Object.fromEntries(new FormData(e.target)),
    });
    refreshServices(await rpc("services.list"));
    $("service-dialog").close();
    e.target.reset();
    await selectProject(s.id);
    if (s.session) await loadSession(s.session);
    else if (state.sessions.length) await loadSession(state.sessions[0]);
    notice("项目已就绪，开始新会话吧");
  } catch (err) {
    notice(err.message);
  } finally {
    button.disabled = false;
  }
};
$("run-form").onsubmit = async (e) => {
  e.preventDefault();
  if ($("send-run").disabled) return;
  const files=window.chatAttachments?.snapshot() || [];
  const prompt = $("prompt").value.trim() || (files.length ? "请查看附件。" : "");
  if (!prompt || !state.session || !service()) return;
  if(window.chatAttachments?.busy()){notice("附件正在上传，请稍候");return}
  if (!state.peer || state.peer.ws.readyState !== WebSocket.OPEN) {
    notice("请先连接设备");
    return;
  }
  if (state.session.kind === "im") {
    const context=draftContext(), session=state.session, text=$("prompt").value, peer=state.peer;
    const button = $("send-run"); button.disabled = true;
    try { await rpc("channels.notify", {body:{serviceId:state.serviceId,sessionId:session.id,message:prompt}}); WorkspaceCache.remove("draft",context); if(state.peer===peer && state.session?.id===session.id && $("prompt").value===text){$("prompt").value="";await loadSession(session)} }
    catch (e) { notice(e.message); } finally { button.disabled = false; }
    return;
  }
  if (!state.providers[service().provider]?.available) {
    showProviderSetup(service().provider);
    return;
  }
  if (!state.backgroundRuns) { notice("请更新目标客户端：当前版本不支持离开网页后继续执行和多会话后台任务。"); return; }
  const context=draftContext(), session=state.session, peer=state.peer, project=state.serviceId;
  const text=$("prompt").value, previous=WorkspaceCache.read("pending",context);
  const id=previous?.text===text && JSON.stringify(previous.attachments)===JSON.stringify(files) ? previous.turnId : crypto.randomUUID();
  WorkspaceCache.write("pending",context,{text,attachments:files,turnId:id});
  state.submitting.add(session.id);
  setRunning();
  try {
    const result = await rpc("tasks.run", {
        id,
        serviceId: project,
        sessionId: session.id,
        prompt,
        attachments:files.map(f=>f.id),
    });
    if (WorkspaceCache.read("pending",context)?.turnId === id) WorkspaceCache.remove("pending",context);
    const draft = WorkspaceCache.read("draft",context);
    if (draft?.text === text && JSON.stringify(draft.attachments || []) === JSON.stringify(files)) WorkspaceCache.remove("draft",context);
    if (state.peer===peer && state.serviceId===project && state.session?.id===session.id) {
      state.session=result.session;
      if ($("prompt").value===text && JSON.stringify(window.chatAttachments?.snapshot() || [])===JSON.stringify(files)) { $("prompt").value=""; window.chatAttachments?.restore([]); }
      await loadSession(result.session);
    }
  } catch (err) {
    notice(err.message);
  } finally {
    state.submitting.delete(session.id);
    setRunning();
  }
};
$("prompt").onkeydown = (e) => {
  if (e.key === "Enter" && !e.shiftKey && !e.isComposing && e.keyCode !== 229) {
    e.preventDefault();
    $("run-form").requestSubmit();
  }
};
$("prompt").addEventListener("input",saveCurrentDraft);
document.addEventListener("visibilitychange",()=>{if(document.hidden)saveCurrentDraft();else pollWorkspace().catch(()=>{})});
$("fix-client").onclick=()=>window.openDeviceRepair?.(state.selected).catch(e=>notice(e.message));
$("cancel-run").onclick = async () => {
  try {
    if (state.session?.taskId) {
      const peer = state.peer, session = state.session;
      await rpc("tasks.cancel", {runId:session.taskId});
      if (state.peer === peer && state.session?.id === session.id) await pollWorkspace();
    }
  } catch (e) {
    notice(e.message);
  }
};
window.addEventListener("beforeunload", () => {
  saveCurrentDraft();
  state.peer?.ws.close();
});
setInterval(refresh, 10000);
setInterval(() => { if (!document.hidden) refreshRecentSessions(); }, 60000);
document.addEventListener("visibilitychange", () => {
  if (!document.hidden) {
    renderSessions();
    refreshRecentSessions();
  }
});
window.addEventListener("popstate", () => syncSessionRoute().catch(error => notice(error.message)));
window.addEventListener("hashchange", () => syncSessionRoute().catch(error => notice(error.message)));
let workspacePoll;
setInterval(() => pollWorkspace().catch(()=>{}), 4000);
(async () => {
  try {
    await signedIn();
  } catch (e) {
    if (e.message !== "please sign in") notice(e.message);
  }
})();

function decodeChunks(pending) {
  const data = new Uint8Array(pending.chunkSize);
  let offset = 0;
  for (const chunk of pending.chunks) {
    data.set(chunk, offset);
    offset += chunk.length;
  }
  return JSON.parse(new TextDecoder().decode(data));
}
async function openSayso() {
  saveCurrentDraft();
  if (state.mode === "sayso") { closeDrawers(); return; }
  if (!state.sayso || !state.peer || !service()) throw Error("请先选择项目并连接已更新的客户端");
  const peer = state.peer, project = service();
  const binding = await rpc("sayso.open", {serviceId:project.id});
  const module = await import(`${basePath}/sayso/sayso.js`);
  if (state.peer !== peer || state.serviceId !== project.id) throw Error("项目已改变，请重新打开");
  closeDrawers(); state.mode = "sayso";
  const host = $("sayso-root");
  const dispose = module.mount(host, async (method,path,body) => {
    if (state.peer !== peer) throw Error("客户端连接已断开，请保存录音备份后重新连接");
    if (path === "/api/assistants" && method === "GET") return api(path);
    return rpc("sayso.call", {method,path,body,serviceId:project.id});
  }, () => {
    dispose(); if (state.peer !== peer) return; host.hidden = true; state.mode = "web"; closeSayso = null; renderSessions(); renderChat();
  }, `${project.name} · 完整授权`, {
    projectId:binding.id, sessionId:binding.pinnedSessionId, ceo:project.scope==="account",
    onTaskCreated:async (id, target) => {
      if (state.peer !== peer) return;
      await refreshSessions();
      notice(target ? "已派给 "+target+"，完成后将回报 CEO" : "已创建项目下的新 Web 会话，可在会话列表查看执行进度");
    },
  });
  closeSayso = () => dispose.close();
  renderSessions(); renderChat();
}

// Directory suggestions are transient and fetched only from the connected Agent.
let directoryRevision = 0,
  directorySkipFocus = false,
  directoryTimer,
  directoryItems = [],
  directoryActive = -1,
  directoryPage;
function closeDirectoryPicker() {
  directoryRevision++;
  clearTimeout(directoryTimer);
  directoryItems = [];
  directoryActive = -1;
  $("directory-picker").hidden = true;
  $("directory-options").replaceChildren();
  $("workspace-input").setAttribute("aria-expanded", "false");
  $("workspace-input").removeAttribute("aria-activedescendant");
}
function activateDirectory(index) {
  directoryActive = index;
  const input = $("workspace-input");
  for (const [i, row] of [...$("directory-options").children].entries()) {
    row.setAttribute("aria-selected", String(i === index));
    row.classList.toggle("active", i === index);
  }
  const row = $("directory-options").children[index];
  if (row) {
    input.setAttribute("aria-activedescendant", row.id);
    row.scrollIntoView({ block: "nearest" });
  } else input.removeAttribute("aria-activedescendant");
}
function chooseDirectory(item) {
  $("workspace-input").value = item.path;
  closeDirectoryPicker();
  directorySkipFocus = true;
  $("workspace-input").focus({ preventScroll: true });
  directorySkipFocus = false;
  $("directory-status").textContent = "已选择目录。再次输入可继续搜索或修改。";
}
async function findDirectories(path = "", query = $("workspace-input").value) {
  if (!state.directorySearch || !$("service-dialog").open) return;
  const revision = ++directoryRevision,
    peer = state.peer;
  clearTimeout(directoryTimer);
  directoryItems = [];
  directoryActive = -1;
  directoryPage = null;
  $("directory-create").disabled = true;
  $("directory-parent").hidden = true;
  $("directory-base").textContent = "正在查找…";
  $("directory-options").replaceChildren();
  $("workspace-input").removeAttribute("aria-activedescendant");
  $("directory-picker").hidden = false;
  $("workspace-input").setAttribute("aria-expanded", "true");
  $("directory-options").setAttribute("aria-busy", "true");
  $("directory-status").textContent = "正在目标电脑查找目录…";
  try {
    const result = await rpc("directories.search", { path, search: query });
    if (
      revision !== directoryRevision ||
      state.peer !== peer ||
      !$("service-dialog").open
    )
      return;
    directoryPage = result;
    $("directory-create").disabled = !result.base;
    directoryItems = result.directories;
    $("directory-parent").hidden = !result.parent;
    $("directory-base").textContent = result.base || "根目录与已注册项目";
    $("directory-base").title = result.base || "";
    if (result.recursive) $("directory-base").textContent = "按目录名搜索";
    const fragment = document.createDocumentFragment();
    for (const [index, item] of directoryItems.entries()) {
      const row = node("div", undefined, "directory-option");
      row.id = `directory-option-${index}`;
      row.setAttribute("role", "option");
      row.setAttribute("aria-selected", "false");
      row.title = item.path;
      const select = node("button", undefined, "directory-select");
      select.type = "button";
      select.tabIndex = -1;
      select.append(node("strong", "▱ " + item.name), node("span", item.path));
      select.onclick = () => chooseDirectory(item);
      const browse = node("button", "›", "directory-browse");
      browse.type = "button";
      browse.tabIndex = -1;
      browse.setAttribute("aria-label", "浏览子目录 " + item.name);
      browse.title = "浏览子目录";
      browse.onclick = () => browseDirectory(item.path);
      row.onpointerenter = () => activateDirectory(index);
      row.append(select, browse);
      fragment.append(row);
    }
    $("directory-options").replaceChildren(fragment);
    const hint = result.recursive
      ? "已搜索最多 5 层目录；输入完整路径可继续缩小范围。"
      : "点击名称选定，点击 › 浏览子目录。";
    $("directory-status").textContent =
      (directoryItems.length
        ? `${directoryItems.length} 个候选。`
        : "没有匹配目录。尝试更完整的路径，或从授权根目录浏览。") +
      (result.truncated ? "结果不完整，请细化目录名或路径。" : hint);
  } catch (error) {
    if (revision === directoryRevision && state.peer === peer)
      $("directory-status").textContent = error.message;
  } finally {
    if (revision === directoryRevision)
      $("directory-options").removeAttribute("aria-busy");
  }
}
function browseDirectory(path) {
  $("workspace-input").value = path;
  findDirectories(path, "");
  $("workspace-input").focus({ preventScroll: true });
}
$("workspace-input").addEventListener("focus", () => {
  if (!directorySkipFocus && $("directory-picker").hidden) findDirectories();
});
$("workspace-input").addEventListener("input", () => {
  closeDirectoryPicker();
  directoryTimer = setTimeout(() => findDirectories(), 250);
});
$("workspace-input").addEventListener("keydown", (event) => {
  if (event.isComposing) return;
  if (event.key === "Escape" && !$("directory-picker").hidden) {
    event.preventDefault();
    event.stopPropagation();
    closeDirectoryPicker();
    return;
  }
  if (["ArrowDown", "ArrowUp"].includes(event.key)) {
    event.preventDefault();
    if ($("directory-picker").hidden) {
      findDirectories();
      return;
    }
    if (!directoryItems.length) return;
    activateDirectory(
      directoryActive < 0
        ? event.key === "ArrowDown"
          ? 0
          : directoryItems.length - 1
        : (directoryActive +
            (event.key === "ArrowDown" ? 1 : -1) +
            directoryItems.length) %
            directoryItems.length,
    );
  } else if (event.key === "Enter" && directoryActive >= 0) {
    event.preventDefault();
    chooseDirectory(directoryItems[directoryActive]);
  } else if (event.key === "ArrowRight" && directoryActive >= 0) {
    event.preventDefault();
    browseDirectory(directoryItems[directoryActive].path);
  }
});
$("service-form").addEventListener("focusout", (event) => {
  if (
    event.relatedTarget &&
    event.relatedTarget !== $("workspace-input") &&
    !$("directory-picker").contains(event.relatedTarget)
  )
    closeDirectoryPicker();
});
$("directory-roots").onclick = () => {
  $("workspace-input").value = "";
  findDirectories("", "");
  $("workspace-input").focus({ preventScroll: true });
};
$("directory-parent").onclick = () => {
  if (directoryPage?.parent) browseDirectory(directoryPage.parent);
};
let directoryCreateTarget;
$("directory-create").onclick = () => {
  if (!state.directoryCreate || !state.peer || !directoryPage?.base) return;
  directoryCreateTarget = {peer:state.peer, path:directoryPage.base};
  $("directory-create-parent").textContent = directoryCreateTarget.path;
  $("directory-create-name").value = "";
  $("directory-create-error").textContent = "";
  $("directory-create-submit").disabled = false;
  $("directory-create-dialog").showModal();
  $("directory-create-name").focus();
};
$("directory-create-form").onsubmit = async event => {
  event.preventDefault();
  const target = directoryCreateTarget;
  if (!target || $("directory-create-submit").disabled) return;
  $("directory-create-submit").disabled = true;
  $("directory-create-error").textContent = "";
  try {
    const result = await rpc("directories.create", {path:target.path, title:$("directory-create-name").value});
    if (state.peer !== target.peer) return;
    if (directoryCreateTarget !== target || !$("directory-create-dialog").open || !$("service-dialog").open) {
      notice((result.created ? "文件夹已创建：" : "文件夹已存在：") + result.path);
      return;
    }
    $("directory-create-dialog").close();
    chooseDirectory(result);
    $("directory-status").textContent = result.created ? "文件夹已创建并选中，可以注册项目。" : "文件夹已存在并选中，原有内容保留。";
  } catch (error) {
    if (directoryCreateTarget === target && state.peer === target.peer) $("directory-create-error").textContent = error.message;
  } finally {
    if (directoryCreateTarget === target) $("directory-create-submit").disabled = false;
  }
};
$("directory-create-dialog").addEventListener("close", () => { if (!$("directory-create-dialog").open) directoryCreateTarget = null; });
$("directory-create-cancel").onclick = () => $("directory-create-dialog").close();
$("service-dialog").addEventListener("close", () => { if ($("directory-create-dialog").open) $("directory-create-dialog").close(); });
window.addEventListener("remote-agent-disconnected", () => { if ($("directory-create-dialog").open) $("directory-create-dialog").close(); });
$("service-dialog").addEventListener("close", closeDirectoryPicker);
document.addEventListener("pointerdown", (event) => {
  if (
    !$("directory-picker").contains(event.target) &&
    event.target !== $("workspace-input")
  )
    closeDirectoryPicker();
});

function linkedSessionRoute() {
  const query = new URLSearchParams(location.search);
  if (query.get("client")) return query;
  return location.hash.startsWith("#client=") ? new URLSearchParams(location.hash.slice(1)) : null;
}
function sessionURL(client, project, session, recent = false) {
  const url = new URL(location.href);
  url.hash = "";
  for (const [key, value] of Object.entries({client, project, session})) {
    if (value) url.searchParams.set(key, value);
    else url.searchParams.delete(key);
  }
  if (recent) url.searchParams.set("view", "recent");
  else if (url.searchParams.get("view") === "recent") url.searchParams.delete("view");
  return url;
}
function paintSessionRoute(route) {
  state.sessionRoute = route;
  $("app").classList.toggle("recent-mode", route.recent);
  $("app").classList.toggle("recent-overview", route.overview);
  $("recent-pane").hidden = !route.recent;
  $("recent-back").hidden = route.view === "todo-session";
  $("conversations-resizer").setAttribute("aria-controls", route.recent ? "recent-pane" : "conversations-pane");
  renderRecentSessions();
}
function recordSessionRoute(session, automatic) {
  const route = state.sessionRoute;
  if (!route || route.view === "todo-session" || route.view === "todos") return;
  if (automatic && (route.overview || route.client !== state.selected.id || route.project !== state.serviceId)) return;
  if (route.client === state.selected.id && route.project === state.serviceId && route.session === session) return;
  const url = sessionURL(state.selected.id, state.serviceId, session, route.recent);
  history[automatic ? "replaceState" : "pushState"](null, "", url);
  paintSessionRoute({...route, href:url.href, overview:false, client:state.selected.id, project:state.serviceId, session});
}
async function openRecentHome(replace = false) {
  if (!state.user || (closeSayso && !(await closeSayso()))) return false;
  const url = sessionURL();
  url.searchParams.delete("view");
  const fromTodos = new URLSearchParams(location.search).get("view") === "todos";
  if (url.href !== location.href) history[replace ? "replaceState" : "pushState"](null, "", url);
  closeDrawers();
  const ready = syncSessionRoute(true);
  if (fromTodos) window.dispatchEvent(new PopStateEvent("popstate"));
  await ready;
  return true;
}
window.remoteAgentAndroidReopen = () => openRecentHome(true).catch(error => notice(error.message));

async function syncSessionRoute(force = false) {
  if (!state.user || (!force && state.sessionRoute?.href === location.href)) return;
  const linked = linkedSessionRoute(), view = new URLSearchParams(location.search).get("view");
  if (view === "todos") return;
  const client = linked?.get("client"), project = linked?.get("project"), session = linked?.get("session");
  const overview = !client && view !== "todo-session";
  const route = {href:location.href, view, client, project, session, overview, recent:overview || view === "recent"};
  paintSessionRoute(route);
  closeDrawers();
  if (overview) {
    return refreshRecentSessions();
  }
  refreshRecentSessions();
  const agent = state.agents.find(row => row.id === client);
  if (agent) return connectDevice(agent, {projectId:project, sessionId:session});
  if (client) notice("目标客户端已不可用");
}
function recentLocation(row) {
  const client = state.agents.find(agent => agent.id === row.clientId);
  const project = client?.services?.find(project => project.id === row.projectId && !project.archivedAt);
  return project ? {client, project} : null;
}
function unreadDot() {
  const dot = node("span", undefined, "completion-dot");
  dot.title = "有未读的任务结果";
  dot.setAttribute("role", "img");
  dot.setAttribute("aria-label", dot.title);
  return dot;
}
function completionIdentity(client, project, session) {
  return JSON.stringify([client, project, session]);
}
function sessionCompletionUnread(session) {
  const key = completionIdentity(state.selected?.id, state.serviceId, session.id);
  return (session.lastCompletionAt || 0) > Math.max(session.readCompletionAt || 0, state.completionReads?.get(key)?.at || 0);
}
function recentCompletionUnread(row) {
  const key = completionIdentity(row.clientId, row.projectId, row.sessionId);
  return (row.unreadCompletionAt || 0) > (state.completionReads?.get(key)?.at || 0);
}
async function acknowledgeSessionCompletion(session) {
  const route = state.sessionRoute, account = state.user?.id;
  if (!account || !route?.session || route.client !== state.selected?.id || route.project !== state.serviceId || route.session !== session.id ||
      document.hidden || document.body.classList.contains("show-todos") || !$("chat-pane").getClientRects().length || !sessionCompletionUnread(session)) return;
  const key = completionIdentity(route.client, route.project, session.id), reads = state.completionReads ||= new Map();
  const entry = reads.get(key) || {at:0, pending:0}, completedAt = session.lastCompletionAt;
  if (entry.pending >= completedAt) return;
  entry.pending = completedAt;
  reads.set(key, entry);
  try {
    const readAt = await rpc("sessions.mark-read", {serviceId:route.project, sessionId:session.id, body:completedAt});
    if (state.completionReads !== reads || typeof readAt !== "number") return;
    entry.at = Math.max(entry.at, readAt);
    if (state.selected?.id === route.client && state.serviceId === route.project) {
      const update = row => row.id === session.id ? {...row, readCompletionAt:Math.max(row.readCompletionAt || 0, readAt)} : row;
      state.sessions = state.sessions.map(update);
      if (state.session?.id === session.id) { state.session = update(state.session); cacheCurrentSession(); }
      renderSessions();
    }
    renderRecentSessions();
    await state.recent?.request;
    if (state.completionReads === reads) refreshRecentSessions();
  } catch {} finally {
    if (entry.pending === completedAt) entry.pending = 0;
  }
}
function renderRecentSessions() {
  const route = state.sessionRoute;
  if (!route?.recent) return;
  const feed = state.recent;
  const rows = (feed?.rows || []).map(row => ({row, location:recentLocation(row)})).filter(item => item.location);
  $("recent-status").textContent = feed?.status || (rows.length ? `${rows.length} 个会话 · 按回复时间排序` : "正在加载最新会话…");
  const signature = JSON.stringify([state.selected?.id, state.serviceId, state.session?.id, rows.map(({row, location}) => [row, recentCompletionUnread(row), location.client.name, location.project.name, location.client.online])]);
  const list = $("recent-list");
  if (list.dataset.signature === signature) return;
  list.dataset.signature = signature;
  list.replaceChildren(...rows.map(({row, location:{client, project}}) => {
    const card = node("a", undefined, "recent-card");
    card.href = sessionURL(client.id, project.id, row.sessionId, true).href;
    if (state.selected?.id === client.id && state.serviceId === project.id && state.session?.id === row.sessionId) card.setAttribute("aria-current", "true");
    const heading = node("strong", row.title || "新会话");
    if (recentCompletionUnread(row)) heading.prepend(unreadDot());
    card.append(heading, node("small", `${client.name} / ${project.name}${client.online ? "" : " · 离线"}`), node("span", row.preview), node("small", new Date(row.replyAt).toLocaleString()));
    card.onclick = event => {
      if (event.button || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
      event.preventDefault();
      openWorkspace(client, project.id, row.sessionId, true).catch(error => notice(error.message));
    };
    return card;
  }));
}
async function refreshRecentSessions() {
  const route = state.sessionRoute, account = state.user?.id;
  if (!route || !account || route.view === "todo-session" || new URLSearchParams(location.search).get("view") === "todos") return;
  const feed = state.recent ||= {rows:WorkspaceCache.read("recent-sessions", [account]) || [], status:""};
  feed.request ||= api("/api/recent-sessions").then(data => {
    if (state.recent !== feed) return;
    const synced = new Set(data.synced);
    const unread = new Set(data.unreadClients || []);
    const unreadProjects = new Map();
    for (const client of state.agents) {
      if (!synced.has(client.id) && state.unreadClients?.has(client.id)) unread.add(client.id);
      const projects = data.unreadProjects?.[client.id] ?? state.unreadProjects?.get(client.id);
      if (projects?.length) unreadProjects.set(client.id, projects);
    }
    const projectsChanged = JSON.stringify([...unreadProjects]) !== JSON.stringify([...(state.unreadProjects || [])]);
    const clientsChanged = unread.size !== state.unreadClients?.size || [...unread].some(id => !state.unreadClients?.has(id));
    if (clientsChanged) {
      state.unreadClients = unread;
      WorkspaceCache.write("unread-clients", [account], [...unread]);
    }
    if (projectsChanged) {
      state.unreadProjects = unreadProjects;
      WorkspaceCache.write("unread-projects", [account], [...unreadProjects]);
    }
    if (clientsChanged || projectsChanged) renderDevices();
    feed.rows = [...data.sessions, ...feed.rows.filter(row => !synced.has(row.clientId))]
      .filter(recentLocation).sort((first, second) => second.replyAt - first.replyAt || first.clientId.localeCompare(second.clientId) || first.sessionId.localeCompare(second.sessionId)).slice(0, 30);
    feed.status = data.missing.length ? `${data.missing.length} 台客户端未同步（离线、繁忙或需升级）` : feed.rows.length ? "" : "还没有会话收到回复";
    WorkspaceCache.write("recent-sessions", [account], feed.rows);
  }).catch(() => { feed.status = "暂时无法刷新最新会话，显示已缓存数据"; }).finally(() => { feed.request = null; });
  renderRecentSessions();
  await feed.request;
  if (state.recent !== feed) return;
  renderRecentSessions();
  if (state.sessionRoute !== route || route.href !== location.href || !route.overview || route.previewOpened || state.mode === "sayso") return;
  const row = feed.rows.find(recentLocation);
  if (!row) {
    if (state.session) resetWorkspace();
    return;
  }
  route.previewOpened = true;
  const {client, project} = recentLocation(row);
  try { await connectDevice(client, {projectId:project.id, sessionId:row.sessionId}); }
  catch (error) { if (state.sessionRoute === route) notice(error.message); }
}
async function pollSession() {
  const session = state.session, peer = state.peer, revision = state.readRevision, project = state.serviceId;
  if (!session || !peer || peer.connecting || state.mode === "sayso" || state.loadingSession === revision) return;
  if (state.historyReady === false) return loadSession(session, {refreshOnly:true});
  let cursor = state.entries.at(-1)?.seq || 0;
  do {
    const page = await rpc("sessions.get", {sessionId:session.id,cursor});
    if (state.peer !== peer || state.serviceId !== project || state.session?.id !== session.id || state.readRevision !== revision || state.mode === "sayso") return;
    if (page.session.serviceId !== project) throw Error("会话不属于当前项目");
    state.session = page.session;
    state.historyLocal = false;
    setRunning();
    if (page.entries.length) mergeEntries(page.entries);
    else cacheCurrentSession();
    state.sessions = state.sessions.map(row => row.id === session.id ? page.session : row);
    renderSessions();
    cursor = page.nextCursor || 0;
    if (!cursor && page.session.lastCompletionAt) acknowledgeSessionCompletion(page.session);
  } while (cursor);
}
async function pollWorkspace() {
  if (document.hidden || !state.peer || !service() || $("app").hidden) return;
  const peer = state.peer, project = state.serviceId, revision = state.readRevision, mode = state.mode;
  if (workspacePoll?.peer === peer && workspacePoll.project === project && workspacePoll.revision === revision && workspacePoll.mode === mode) return workspacePoll.promise;
  const poll = {peer, project, revision, mode};
  workspacePoll = poll;
  // Each view has its own in-flight poll. A slow reply from a previous view
  // neither delays the new session nor changes its history or controls.
  poll.promise = Promise.allSettled([refreshSessions(false, true), pollSession()]);
  try { await poll.promise; }
  finally { if (workspacePoll === poll) workspacePoll = null; }
}
