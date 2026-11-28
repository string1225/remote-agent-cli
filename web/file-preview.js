(() => {
  const dialog = $("attachment-preview"), content = $("attachment-preview-content"), heading = $("attachment-preview-title");
  const sharedPath = new URL("./files/", document.baseURI).pathname;
  const imageName = name => /\.(apng|avif|bmp|gif|ico|jfif|jpe|jpe?g|png|svg|webp)$/i.test(name);
  const rasterType = type => ["image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp", "image/x-icon"].includes(type);
  let current, trigger, objectURL, linkVersion = 0;

  function reset() {
    current?.abort();
    if (objectURL) URL.revokeObjectURL(objectURL);
    objectURL = "";
  }
  dialog.addEventListener("close", () => {
    if (dialog.open) return;
    reset(); content.replaceChildren();
    if (trigger?.isConnected) trigger.focus();
  });

  function downloadLink(href, name = "") {
    const link = node("a", "下载文件", "secondary");
    link.href = href; link.download = name; link.dataset.skipImagePreview = "";
    return link;
  }
  function sharedFilename(disposition) {
    const value = disposition || "";
    const encoded = /;\s*filename\*=UTF-8''([^;]+)/i.exec(value)?.[1];
    if (encoded) {
      try { return decodeURIComponent(encoded.trim()); } catch {}
    }
    const plain = /;\s*filename=(?:"((?:[^"\\]|\\.)*)"|([^;]+))/i.exec(value);
    return plain?.[1]?.replace(/\\(.)/g, "$1") || plain?.[2]?.trim() || "";
  }
  async function open(name, load, opener, fallback) {
    linkVersion++; reset();
    const controller = new AbortController(), {signal} = controller;
    current = controller; trigger = opener || document.activeElement;
    heading.textContent = name || "图片预览";
    const status = node("p", "正在读取文件…", "muted");
    status.setAttribute("role", "status");
    content.replaceChildren(status);
    if (!dialog.open) dialog.showModal();
    function unavailable(message) {
      if (signal.aborted || !dialog.open) return;
      status.hidden = false; status.textContent = message;
      if (fallback) {
        const path = node("button", "查看文件路径", "secondary");
        path.type = "button";
        path.onclick = () => { dialog.close(); fallback(); };
        content.append(path);
      }
    }
    try {
      const info = await load(signal);
      if (signal.aborted || !dialog.open) return;
      if (info.blob) objectURL = URL.createObjectURL(info.blob);
      const url = info.url || objectURL;
      if (info.download) content.append(downloadLink(info.download === true ? url : info.download, info.downloadName || ""));
      if (!info.image) { status.remove(); return; }
      status.textContent = "正在加载图片…";
      const img = node("img");
      img.alt = name || "图片预览"; img.hidden = true; img.referrerPolicy = "no-referrer";
      img.onload = () => { status.hidden = true; img.hidden = false; };
      img.onerror = () => { img.remove(); unavailable("无法预览这张图片，文件可能已失效或格式不受支持。"); };
      content.insertBefore(img, status.nextSibling); img.src = url;
    } catch (error) {
      if (!signal.aborted && dialog.open) unavailable(error.message || "无法读取图片");
    }
  }

  async function localImage(path, route, signal) {
    const peer = state.peer;
    if (!route?.clientId || !route.projectId || peer?.clientId !== route.clientId) {
      throw Error("请连接该图片所在的客户端和项目后重试。");
    }
    const chunks = [];
    let cursor = 0, size, mime;
    do {
      signal.throwIfAborted();
      if (state.peer !== peer) throw Error("客户端连接已改变，请重新预览。");
      const result = await rpc("workspace.image", {serviceId:route.projectId, path, cursor});
      if (size === undefined) { size = result.size; mime = result.mime; }
      if (!Number.isInteger(size) || size <= 0 || size > 10 * 1024 * 1024 || !rasterType(mime) || size !== result.size || mime !== result.mime || !Number.isInteger(result.nextOffset) || result.nextOffset <= cursor || result.nextOffset > size) {
        throw Error("图片数据无效或文件已变更。");
      }
      const chunk = Uint8Array.from(atob(result.data), char => char.charCodeAt(0));
      if (chunk.length !== result.nextOffset - cursor) throw Error("图片分片无效。");
      chunks.push(chunk); cursor = result.nextOffset;
    } while (cursor < size);
    return {blob:new Blob(chunks, {type:mime}), image:true, download:true, downloadName:path.split(/[\\/]/).pop()};
  }

  function handleLink(event) {
    if (event.defaultPrevented || (event.type === "auxclick" && event.button !== 1)) return;
    const link = event.target.closest?.("a[href]");
    if (!link || "skipImagePreview" in link.dataset) return;
    let url;
    try { url = new URL(link.href, document.baseURI); } catch { return; }
    if (!["http:", "https:"].includes(url.protocol) || url.username || url.password) return;
    const sameSite = url.origin === location.origin, basename = url.pathname.split("/").pop();
    const shared = sameSite && url.pathname.startsWith(sharedPath) && /^[A-Za-z0-9_-]{43}$/.test(url.pathname.slice(sharedPath.length)) && url.searchParams.get("view") !== "1";
    let name = link.getAttribute("download") || basename;
    try { name = decodeURIComponent(name); } catch {}
    if (!shared && ((!sameSite && url.protocol !== "https:") || !imageName(name))) return;
    event.preventDefault();
    if (!shared) {
      open(name, () => ({url:url.href, image:true, download:sameSite && url.href, downloadName:name}), link);
      return;
    }
    url.searchParams.delete("image");
    const version = ++linkVersion, original = url.href;
    fetch(original, {method:"HEAD", redirect:"error"}).then(response => {
      if (version !== linkVersion || !link.isConnected) return;
      if (!response.ok) throw Error("分享文件无法访问，链接可能已失效。");
      const filename = sharedFilename(response.headers.get("Content-Disposition"));
      if (rasterType(response.headers.get("X-File-Preview-Type"))) {
        url.searchParams.set("image", "1");
        open(filename || link.textContent.trim(), () => ({url:url.href, image:true, download:original, downloadName:filename}), link);
      } else {
        const download = downloadLink(original, filename);
        document.body.append(download); download.click(); download.remove();
      }
    }).catch(() => {
      if (version === linkVersion && link.isConnected) notice("分享文件无法访问，链接可能已失效。");
    });
  }

  document.addEventListener("click", handleLink);
  document.addEventListener("auxclick", handleLink);
  window.filePreview = {
    open, rasterType, imageName,
    local: (path, route, opener, fallback) => open(path.split(/[\\/]/).pop(), signal => localImage(path, route, signal), opener, fallback),
  };
})();
