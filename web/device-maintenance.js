/* Device-owned maintenance keeps its own relay, so switching chats preserves drafts. */
(() => {
  const menu = $("device-menu");
  const entry = node("button", "更新与工具 ›"); entry.type="button";entry.role="menuitem";entry.id="device-menu-maintenance";entry.setAttribute("aria-haspopup","menu");entry.setAttribute("aria-expanded","false");menu.insertBefore(entry,$("device-menu-delete"));
  const submenu=node("div",undefined,"context-menu maintenance-submenu");submenu.role="menu";submenu.hidden=true;submenu.setAttribute("aria-label","客户端更新与工具");
  const clientButton=node("button","更新客户端"),codexButton=node("button","安装／更新 Codex CLI");for(const button of [clientButton,codexButton]){button.type="button";button.role="menuitem";submenu.append(button)}document.body.append(submenu);
  const dialog=node("dialog");dialog.id="device-maintenance-dialog";dialog.setAttribute("aria-labelledby","device-maintenance-title");
  dialog.innerHTML=`
    <div class="dialog-head"><h2 id="device-maintenance-title">客户端维护</h2><button class="icon-button" type="button" aria-label="关闭">×</button></div>
    <p id="maintenance-target" class="muted"></p><p id="maintenance-version" class="small muted"></p>
    <ol class="maintenance-steps"><li>准备</li><li>下载与校验</li><li>安装或切换</li><li>确认结果</li></ol>
    <p id="maintenance-message" class="progress-message" role="status"></p>
    <details id="maintenance-response" hidden>
      <summary>详细响应</summary>
      <dl class="maintenance-response-meta">
        <dt>请求地址</dt><dd id="maintenance-response-url"></dd>
        <dt>HTTP 状态</dt><dd id="maintenance-response-status"></dd>
      </dl>
      <pre id="maintenance-response-body"></pre>
      <p id="maintenance-response-note" class="small muted" hidden></p>
    </details>
    <progress id="maintenance-progress" max="1" hidden></progress><p id="maintenance-bytes" class="small muted"></p>
    <a id="maintenance-msi" class="secondary" hidden>下载 Windows 安装包</a>
    <div class="maintenance-actions"><button id="maintenance-start" type="button" class="primary">开始更新</button><button id="maintenance-close" type="button" class="secondary">关闭</button></div>
    <p class="small muted">操作在所选客户端上执行。关闭窗口不会取消，之后可重新打开查看结果；任务和录音进行中时请先完成它们。</p>`;
  document.body.append(dialog);let device,current,kind,operation,rpcClient,timer,requestId,revision=0;
  const requestKey=()=>`remote-agent.maintenance.${current.id}.${kind}`;
  function rememberRequest(value){requestId=value;try{if(value)localStorage.setItem(requestKey(),value);else localStorage.removeItem(requestKey())}catch{}}
  function closeSubmenu(){submenu.hidden=true;entry.setAttribute("aria-expanded","false")}
  window.prepareMaintenanceMenu=(next,project)=>{device=next;entry.hidden=!!project;entry.disabled=!next.online;entry.title=next.online?"远程更新客户端与 Codex CLI":"客户端上线后可远程维护";closeSubmenu()};
  entry.onclick=e=>{e.stopPropagation();const rect=entry.getBoundingClientRect();submenu.hidden=false;entry.setAttribute("aria-expanded","true");submenu.style.left=Math.max(8,Math.min(rect.right+5,innerWidth-submenu.offsetWidth-8))+"px";submenu.style.top=Math.max(8,Math.min(rect.top,innerHeight-submenu.offsetHeight-8))+"px";clientButton.disabled=!["windows","darwin","linux"].includes(device.os);clientButton.title=clientButton.disabled?"无法识别客户端系统，请检查客户端配置":"";(clientButton.disabled?codexButton:clientButton).focus()};
  submenu.onpointerdown=e=>e.stopPropagation();submenu.onkeydown=e=>{const buttons=[clientButton,codexButton].filter(b=>!b.disabled);if(["ArrowDown","ArrowUp"].includes(e.key)){e.preventDefault();e.stopPropagation();const index=buttons.indexOf(document.activeElement);buttons[(index+(e.key==="ArrowDown"?1:-1)+buttons.length)%buttons.length].focus()}else if(e.key==="Escape"||e.key==="ArrowLeft"){e.preventDefault();e.stopPropagation();closeSubmenu();entry.focus()}};
  document.addEventListener("pointerdown",e=>{if(!submenu.contains(e.target)&&e.target!==entry)closeSubmenu()});window.addEventListener("resize",closeSubmenu);window.addEventListener("scroll",closeSubmenu,true);
  class MaintenanceRPC {
    constructor(id){this.id=id;this.pending=new Map();this.closed=false}
    async connect(){if(this.ws?.readyState===WebSocket.OPEN)return;if(this.connecting)return this.connecting;
      this.connecting=new Promise((resolve,reject)=>{const ws=new WebSocket(`${location.protocol==="https:"?"wss:":"ws:"}//${location.host}${basePath}/api/agents/${encodeURIComponent(this.id)}/connect`);this.ws=ws;let ready=false;const timeout=setTimeout(()=>{reject(Error("客户端连接超时"));ws.close()},15000);
        ws.onmessage=e=>{try{const message=JSON.parse(e.data);if(message.type==="ready"){if(message.transport!=="relay-v1")throw Error("请更新客户端");ready=true;clearTimeout(timeout);this.ping=setInterval(()=>{if(ws.readyState===WebSocket.OPEN)ws.send(JSON.stringify({type:"ping"}))},20000);resolve()}else if(message.type==="event"&&message.event){const event=message.event,request=this.pending.get(event.id);if(!request)return;if(event.type==="chunk"){request.chunks.push(event.data);return}if(event.type==="result"&&event.data?.chunked){const bytes=request.chunks.map(chunk=>Uint8Array.from(atob(chunk),c=>c.charCodeAt(0)));const all=new Uint8Array(bytes.reduce((n,b)=>n+b.length,0));let offset=0;for(const b of bytes){all.set(b,offset);offset+=b.length}event.data=JSON.parse(new TextDecoder().decode(all))}if(event.type==="result"||event.type==="error"){clearTimeout(request.timer);this.pending.delete(event.id);event.type==="error"?request.reject(Error(event.error||"维护操作失败")):request.resolve(event.data)}}else if(message.type==="error")throw Error(message.error||"连接失败")}catch(error){reject(error);ws.close()}};
        ws.onclose=()=>{clearTimeout(timeout);clearInterval(this.ping);if(!ready)reject(Error("客户端暂未上线"));for(const request of this.pending.values()){clearTimeout(request.timer);request.reject(Error("客户端连接已断开"))}this.pending.clear();this.connecting=null};ws.onerror=()=>{if(!ready)reject(Error("无法连接客户端"))};
      });try{await this.connecting}catch(error){this.connecting=null;throw error}
    }
    async call(type,body={}){if(this.closed)throw Error("维护窗口已关闭");await this.connect();return new Promise((resolve,reject)=>{const id=crypto.randomUUID(),timer=setTimeout(()=>{this.pending.delete(id);reject(Error("客户端响应超时"))},20000);this.pending.set(id,{resolve,reject,timer,chunks:[]});this.ws.send(JSON.stringify({type:"request",request:{id,type,body}}))})}
    close(){this.closed=true;clearInterval(this.ping);this.ws?.close()}
  }
  const active=()=>operation&&["queued","running"].includes(operation.status);
  function renderHTTPResponse(response) {
    const details = $("maintenance-response");
    details.hidden = !response;
    if (!response) details.open = false;
    $("maintenance-response-url").textContent = response?.url ?? "";
    $("maintenance-response-status").textContent = response?.statusCode ?? "";
    const body = $("maintenance-response-body");
    body.textContent = response?.body ?? "";
    body.hidden = !response?.body;
    const note = $("maintenance-response-note");
    note.hidden = !response || (!!response.body && !response.truncated);
    note.textContent = response?.truncated ? "正文仅显示开头。" : "此响应没有可显示的正文。";
  }
  function render(){
    const failed = operation?.status === "failed";
    const stages={queued:0,preparing:0,release:0,download:1,installing:2,checking_binary:2,checking_tasks:2,restarting:2,verifying:3,rollback:3,complete:4,interrupted:3,check_required:3};
    const step = stages[operation?.failedStage || operation?.stage] ?? (failed ? -1 : 0);
    [...dialog.querySelectorAll(".maintenance-steps li")].forEach((li,i)=>li.className=i<step?"done":i===step?(failed?"failed":"current"):"");
    $("maintenance-message").textContent=operation?.message||"检查客户端版本和环境后，点击开始。";$("maintenance-message").className="progress-message"+(failed?" error":"");
    renderHTTPResponse(failed ? operation.httpResponse : null);
    $("maintenance-start").disabled=!!active();$("maintenance-start").textContent=operation?.status==="failed"?"重试":kind==="codex"?"安装／更新 Codex CLI":"更新客户端";
    const show=active()&&operation.stage==="download";$("maintenance-progress").hidden=!show;$("maintenance-bytes").textContent="";if(show){if(operation.total>0){$("maintenance-progress").value=Math.min(1,(operation.downloaded||0)/operation.total);$("maintenance-bytes").textContent=`${((operation.downloaded||0)/1048576).toFixed(1)} / ${(operation.total/1048576).toFixed(1)} MiB`}else{$("maintenance-progress").removeAttribute("value");if(operation.downloaded)$("maintenance-bytes").textContent=`已下载 ${(operation.downloaded/1048576).toFixed(1)} MiB`}}
    if(operation?.afterVersion)$("maintenance-version").textContent=(operation.beforeVersion?"更新前版本："+operation.beforeVersion+" · ":"")+"更新后版本："+operation.afterVersion;
    if(operation&&!["queued","running"].includes(operation.status)&&operation.requestId===requestId)rememberRequest(null);
  }
  async function watch(stamp){if(!dialog.open||revision!==stamp)return;try{const next=await rpcClient.call("maintenance.status",{operationId:operation?.id||""});if(revision!==stamp||!dialog.open)return;if(next?.id){operation=next;render()}if(active())timer=setTimeout(()=>watch(stamp),1200);else if(operation?.status==="succeeded"&&state.selected?.id===current.id&&state.peer){try{refreshServices(await rpc("services.list"))}catch{}}}catch(error){if(revision!==stamp||!dialog.open)return;$("maintenance-message").textContent=operation?.kind==="client"&&active()?"客户端正在切换版本，等待重新上线并校对更新结果……":error.message;if(active())timer=setTimeout(()=>watch(stamp),2000)}}
  async function open(next,selectedKind){closeSubmenu();menu.hidden=true;current=next;kind=selectedKind;operation=null;requestId=null;try{requestId=localStorage.getItem(requestKey())}catch{}const stamp=++revision;rpcClient?.close();rpcClient=new MaintenanceRPC(next.id);$("device-maintenance-title").textContent=kind==="codex"?"安装／更新 Codex CLI":"更新客户端";$("maintenance-target").textContent=`${next.name} · ${next.os||"未知系统"} · ID ${next.id}`;$("maintenance-version").textContent="正在读取客户端信息……";$("maintenance-msi").hidden=true;render();$("maintenance-start").disabled=true;dialog.showModal();
    try{const metadata=await rpcClient.call("services.list");if(revision!==stamp||!dialog.open)return;$("maintenance-version").textContent="客户端版本："+(metadata.clientVersion||"未知")+(kind==="codex"?(metadata.providers?.codex?.available?" · Codex CLI 可用":" · 尚未检测到 Codex CLI"):"");if(!metadata.remoteMaintenance||kind==="client"&&!metadata.remoteClientUpdate){$("maintenance-message").textContent=next.os==="windows"?"请先安装支持远程维护的新版 MSI，完成一次宿主升级后可在这里更新。":"请先在目标电脑运行 remote-agent update 并重启客户端，以启用远程更新。之后可直接在这里更新，无需重新绑定或安装脚本。";$("maintenance-msi").hidden=next.os!=="windows";$("maintenance-msi").href=location.origin+basePath+"/downloads/remote-agent-windows-"+(next.arch==="arm64"?"arm64":"amd64")+".msi";return}$("maintenance-start").disabled=false;const latest=await rpcClient.call("maintenance.status");if(revision!==stamp||!dialog.open)return;if(latest?.id&&(["queued","running"].includes(latest.status)||latest.kind===kind)){operation=latest;render();if(active())watch(stamp)}}catch(error){if(revision===stamp&&dialog.open)$("maintenance-message").textContent=error.message}
  }
  $("maintenance-start").onclick=async()=>{const stamp=revision;$("maintenance-start").disabled=true;if(!requestId)rememberRequest(crypto.randomUUID());try{const next=await rpcClient.call("maintenance.start",{kind,requestId});if(revision!==stamp||!dialog.open)return;operation=next;render();watch(stamp)}catch(error){if(revision===stamp&&dialog.open){$("maintenance-message").textContent=error.message+"；重试会核对同一请求，避免重复安装。";$("maintenance-start").disabled=false}}};
  clientButton.onclick=()=>open(device,"client");codexButton.onclick=()=>open(device,"codex");dialog.querySelector(".icon-button").onclick=()=>dialog.close();$("maintenance-close").onclick=()=>dialog.close();dialog.addEventListener("close",()=>{if(dialog.open)return;revision++;clearTimeout(timer);rpcClient?.close()});
  window.openDeviceMaintenance=open;
  const original=window.showInstallCommands;
  window.showInstallCommands=function(result){original(result);let target=$("repair-target-client");if(!result.repair){target?.remove();return}if(!target){target=node("p",undefined,"small muted");target.id="repair-target-client";$("enroll-command-note").before(target)}target.textContent=`目标客户端：${result.agent?.name||""} · ID ${result.agent?.id||""}`+(result.agent?.hostname?` · 原电脑 ${result.agent.hostname}`:"");if(result.windows?.includes("--client-id"))$("enroll-command-note").textContent="修复授权 15 分钟有效。命令会核对目标 ID 和本机机器标识；不匹配时，只有在终端输入 BIND 确认后才会强制改绑。原配置自动备份。"};
})();
