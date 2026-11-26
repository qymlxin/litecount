/**
 * LiteCount Browser SDK
 * Zero-dependency declarative PV/UV client for static websites.
 */
(function (w, d) {
  "use strict";

  var currentScript = d.currentScript;

  function getAttr(name, fallback) {
    return (currentScript && currentScript.getAttribute(name)) || fallback || "";
  }

  // Derive API base from <script src=".../sdk.js"> unless explicitly overridden.
  var apiBase = getAttr("data-api-base", "");
  if (!apiBase && currentScript && currentScript.src) {
    try {
      var parsedUrl = new URL(currentScript.src, w.location.href);
      apiBase = parsedUrl.pathname.replace(/\/sdk\.js$/i, "");
    } catch (_) { }
  }
  apiBase = (apiBase || "/api/s").replace(/\/+$/, "");

  var devMode = getAttr("data-dev", "");
  var targetPath = getAttr("data-path", w.location.pathname || "/");
  var hotParam = getAttr("data-hot", "");
  var coldParam = getAttr("data-cold", "");
  var timeoutMs = parseInt(getAttr("data-timeout", "3000"), 10);
  if (!(timeoutMs > 0)) {
    timeoutMs = 3000;
  }

  var host = w.location.hostname;
  var isLocal =
    w.location.protocol === "file:" ||
    host === "localhost" ||
    host === "127.0.0.1" ||
    host === "::1" ||
    host === "[::1]";

  // Skip hit reporting on local previews unless data-dev="force" is set.
  var shouldHit =
    devMode === "force" ||
    (!isLocal && devMode !== "readonly" && devMode !== "skip");

  function normalizePath(path) {
    if (!path) return "/";
    path = path.split("#")[0].split("?")[0].replace(/\/{2,}/g, "/");
    if (path.charAt(0) !== "/") path = "/" + path;
    if (path !== "/" && !/\.html?$/i.test(path) && path.slice(-1) !== "/") {
      path += "/";
    }
    return path;
  }

  function fetchJSON(url, options) {
    if (typeof w.fetch !== "function") return Promise.reject();
    var controller = typeof w.AbortController === "function" ? new w.AbortController() : null;
    var timer = controller ? w.setTimeout(function () { controller.abort(); }, timeoutMs) : 0;
    var req = Object.assign({ credentials: "same-origin" }, options || {});
    if (controller) req.signal = controller.signal;

    return w.fetch(url, req).then(
      function (res) {
        if (timer) w.clearTimeout(timer);
        if (!res.ok) throw new Error(String(res.status));
        return res.json();
      },
      function (err) {
        if (timer) w.clearTimeout(timer);
        throw err;
      }
    );
  }

  function setStat(name, value) {
    if (value === undefined || value === null) return;
    var els = d.querySelectorAll('[data-stat="' + name + '"]');
    for (var i = 0; i < els.length; i++) {
      els[i].textContent = String(value);
    }
  }

  function dispatch(eventName, detail) {
    try {
      w.dispatchEvent(new w.CustomEvent(eventName, { detail: detail }));
    } catch (_) { }
  }

  var hitData = null;

  function applyHit(data) {
    if (!data) return;
    hitData = data;
    setStat("site_pv", data.site_pv);
    setStat("site_uv", data.site_uv);
    setStat("page_pv", data.page_pv);
    setStat("page_uv", data.page_uv);
    dispatch("litecount:hit", data);
  }

  function renderList(container, kind, items) {
    var cfg = w.LiteCountConfig;
    if (cfg && typeof cfg.renderList === "function") {
      cfg.renderList(container, kind, items);
      return;
    }

    container.textContent = "";
    var ul = d.createElement("ul");
    for (var i = 0; i < items.length; i++) {
      var item = items[i];
      var li = d.createElement("li");
      var link = d.createElement("a");
      link.href = item.path;
      link.textContent = item.title || item.path;
      var count = d.createElement("span");
      count.textContent = " " + String(item.pv);
      li.appendChild(link);
      li.appendChild(count);
      ul.appendChild(li);
    }
    container.appendChild(ul);
  }

  function applyOverview(data) {
    if (!data) return;
    var pages = data.pages || {};

    // Keep fresher post-hit counts if POST /hit already resolved.
    if (!hitData) {
      setStat("site_pv", data.site_pv);
      setStat("site_uv", data.site_uv);
      var currentPV = pages[normalizePath(targetPath)];
      if (currentPV !== undefined) setStat("page_pv", currentPV);
    }

    var pathEls = d.querySelectorAll("[data-stat-path]");
    for (var i = 0; i < pathEls.length; i++) {
      var path = normalizePath(pathEls[i].getAttribute("data-stat-path"));
      pathEls[i].textContent = String(pages[path] !== undefined ? pages[path] : 0);
    }

    var listEls = d.querySelectorAll("[data-stat-list]");
    for (var j = 0; j < listEls.length; j++) {
      var kind = listEls[j].getAttribute("data-stat-list");
      var items = kind === "hot" ? data.hot : kind === "cold" ? data.cold : null;
      if (Array.isArray(items)) {
        renderList(listEls[j], kind, items);
      }
    }

    dispatch("litecount:overview", data);
  }

  var hitSent = false;

  function sendHitOnce() {
    if (hitSent || !shouldHit) return;
    if (d.visibilityState && d.visibilityState !== "visible") return;
    hitSent = true;
    fetchJSON(apiBase + "/hit", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ path: targetPath })
    })
      .then(applyHit)
      .catch(function () { });
  }

  function loadOverviewIfNeeded() {
    var needOverview =
      d.querySelector("[data-stat-path], [data-stat-list]") ||
      (!shouldHit && d.querySelector("[data-stat]"));
    if (!needOverview) return;

    var query = [];
    if (hotParam) query.push("hot=" + encodeURIComponent(hotParam));
    if (coldParam) query.push("cold=" + encodeURIComponent(coldParam));
    var url = apiBase + "/overview" + (query.length ? "?" + query.join("&") : "");
    fetchJSON(url, { method: "GET" })
      .then(applyOverview)
      .catch(function () { });
  }

  function boot() {
    if (shouldHit) {
      if (!d.visibilityState || d.visibilityState === "visible") {
        sendHitOnce();
      } else {
        d.addEventListener("visibilitychange", function onVisible() {
          if (d.visibilityState === "visible") {
            d.removeEventListener("visibilitychange", onVisible);
            sendHitOnce();
          }
        });
      }
    }
    loadOverviewIfNeeded();
  }

  if (d.readyState === "loading") {
    d.addEventListener("DOMContentLoaded", boot, { once: true });
  } else {
    boot();
  }
})(window, document);
