(() => {
  const $ = (id) => document.getElementById(id);

  const ICONS = {
    soundOn: `<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5"/><path d="M15.54 8.46a5 5 0 0 1 0 7.07"/><path d="M19.07 4.93a10 10 0 0 1 0 14.14"/></svg>`,
    soundOff: `<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5"/><line x1="23" y1="9" x2="17" y2="15"/><line x1="17" y1="9" x2="23" y2="15"/></svg>`,
    hash: `<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><line x1="4" y1="9" x2="20" y2="9"/><line x1="4" y1="15" x2="20" y2="15"/><line x1="10" y1="3" x2="8" y2="21"/><line x1="16" y1="3" x2="14" y2="21"/></svg>`,
    stream: `<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="22 12 18 12 15 21 9 3 6 12 2 12"/></svg>`,
    file: `<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/></svg>`,
    copy: `<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>`,
    check: `<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><polyline points="20 6 9 17 4 12"/></svg>`,
    megaphone: `<svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m3 11 18-5v12L3 13v-2z"/><path d="M11.6 16.8a3 3 0 1 1-5.8-1.6"/></svg>`,
  };

  const AVATAR_PALETTE = [
    ["#638cff", "rgba(99,140,255,0.16)"],
    ["#34d399", "rgba(52,211,153,0.16)"],
    ["#f59e0b", "rgba(245,158,11,0.16)"],
    ["#a78bfa", "rgba(167,139,250,0.16)"],
    ["#fb7185", "rgba(251,113,133,0.16)"],
    ["#38bdf8", "rgba(56,189,248,0.16)"],
    ["#d97757", "rgba(217,119,87,0.18)"],
    ["#2dd4bf", "rgba(45,212,191,0.16)"],
  ];

  const state = {
    messages: [],
    config: {
      profileDir: "",
      theme: "obsidian",
      accent: "#638cff",
      chatStyle: "bubbles",
      density: "comfortable",
      fontSize: 14,
      alwaysOnTop: false,
      soundEnabled: true,
      showInlineImages: true,
      alertTypes: [],
      autoCheckUpdates: true,
    },
    draftConfig: null,
    status: { version: "0.2.0", repoUrl: "" },
    profiles: [],
    update: null,
    tab: "all",
    activeConvo: "__stream__",
    search: "",
    unreadByConvo: new Map(),
    freshIds: new Set(),
    imageCache: new Map(),
    pendingNewInView: 0,
  };

  function api() {
    return window.go && window.go.main && window.go.main.App;
  }

  function waitForWails(timeoutMs = 5000) {
    return new Promise((resolve, reject) => {
      const start = Date.now();
      (function check() {
        if (api()) return resolve(api());
        if (Date.now() - start > timeoutMs) {
          return reject(new Error("Wails backend bridge unavailable"));
        }
        setTimeout(check, 25);
      })();
    });
  }

  function esc(s) {
    return String(s ?? "").replace(/[&<>"']/g, (c) => ({
      "&": "&amp;",
      "<": "&lt;",
      ">": "&gt;",
      '"': "&quot;",
      "'": "&#39;",
    }[c]));
  }

  function hashColor(str) {
    let h = 0;
    const s = String(str || "?");
    for (let i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) >>> 0;
    return AVATAR_PALETTE[h % AVATAR_PALETTE.length];
  }

  function initials(name) {
    const clean = String(name || "?").trim();
    const parts = clean.split(/\s+/).filter(Boolean);
    if (parts.length >= 2) return (parts[0][0] + parts[1][0]).toUpperCase();
    return clean.slice(0, 2).toUpperCase();
  }

  function cleanBody(m) {
    const raw = m.message || "";
    if (!raw) return "";
    if (!m.isHtml && !/<[a-z][\s\S]*>/i.test(raw)) return raw.trim();
    const withBreaks = raw
      .replace(/<br\s*\/?>/gi, "\n")
      .replace(/<\/(p|div|li)>/gi, "\n");
    const doc = new DOMParser().parseFromString(withBreaks, "text/html");
    return (doc.body.textContent || raw).replace(/\n{3,}/g, "\n\n").trim();
  }

  function linkifyEscaped(text) {
    const escaped = esc(text);
    return escaped.replace(
      /\b(https?:\/\/[^\s<]+)/gi,
      '<a href="$1" data-ext-url="$1">$1</a>'
    );
  }

  function normalizeDateStr(d) {
    const s = String(d || "").trim();
    const match = s.match(/(\d{4})-(\d{2})-(\d{2})/);
    if (match) return `${match[1]}-${match[2]}-${match[3]}`;
    return s.split(" ")[0] || "";
  }

  function formatDayLabel(dateStr) {
    const iso = normalizeDateStr(dateStr);
    if (!iso) return "";
    const parts = iso.split("-").map(Number);
    if (parts.length !== 3 || parts.some(Number.isNaN)) return iso;
    const d = new Date(parts[0], parts[1] - 1, parts[2]);
    const now = new Date();
    const today = new Date(now.getFullYear(), now.getMonth(), now.getDate());
    const diffDays = Math.round((today - d) / 86400000);
    if (diffDays === 0) return "Today";
    if (diffDays === 1) return "Yesterday";
    if (diffDays > 1 && diffDays < 7) {
      return d.toLocaleDateString(undefined, { weekday: "long" });
    }
    return d.toLocaleDateString(undefined, {
      month: "short",
      day: "numeric",
      year: d.getFullYear() === now.getFullYear() ? undefined : "numeric",
    });
  }

  function formatClock(timeStr) {
    const s = String(timeStr || "").trim();
    const m = s.match(/^(\d{1,2}):(\d{2})(?::\d{2})?\s*(AM|PM)?$/i);
    if (!m) return s;
    let h = parseInt(m[1], 10);
    const min = m[2];
    if (m[3]) return `${h}:${min} ${m[3].toUpperCase()}`;
    const ampm = h >= 12 ? "PM" : "AM";
    h = h % 12 || 12;
    return `${h}:${min} ${ampm}`;
  }

  function formatShortStamp(dateStr, timeStr) {
    const day = formatDayLabel(dateStr);
    if (day === "Today") return formatClock(timeStr);
    return day || formatClock(timeStr);
  }

  function parseMinutes(timeStr) {
    const m = String(timeStr || "").match(/^(\d{1,2}):(\d{2})/);
    if (!m) return null;
    return parseInt(m[1], 10) * 60 + parseInt(m[2], 10);
  }

  function isImagePath(p) {
    return /\.(png|jpe?g|gif|webp)$/i.test(String(p || ""));
  }

  function convoKey(m) {
    if (m.room || m.isChatroom || m.isGroupchat) {
      return "room:" + (m.groupChatKey || m.room || "group");
    }
    if (m.userId && m.userId > 0) {
      return "dm:" + m.userId;
    }
    return "dm:" + (m.peerName || m.from || "unknown").toLowerCase();
  }

  function convoTitle(m) {
    if (m.room) return m.room;
    if (m.isChatroom || m.isGroupchat) return m.groupChatKey || "Group Chat";
    return m.peerName || m.from || "Unknown";
  }

  function playChime() {
    if (!state.config.soundEnabled) return;
    try {
      const ctx = new AudioContext();
      const now = ctx.currentTime;
      const osc = ctx.createOscillator();
      const gain = ctx.createGain();
      osc.type = "sine";
      osc.frequency.setValueAtTime(587.33, now);
      osc.frequency.exponentialRampToValueAtTime(880, now + 0.09);
      gain.gain.setValueAtTime(0.05, now);
      gain.gain.exponentialRampToValueAtTime(0.0008, now + 0.24);
      osc.connect(gain).connect(ctx.destination);
      osc.start(now);
      osc.stop(now + 0.25);
    } catch (_) {}
  }

  function applyAppearance(cfg) {
    document.documentElement.setAttribute("data-theme", cfg.theme || "obsidian");
    document.documentElement.setAttribute("data-density", cfg.density || "comfortable");
    document.documentElement.setAttribute("data-style", cfg.chatStyle || "bubbles");
    document.documentElement.style.setProperty("--accent", cfg.accent || "#638cff");
    document.documentElement.style.setProperty("--font-size", (cfg.fontSize || 14) + "px");

    $("soundToggleBtn").innerHTML = cfg.soundEnabled ? ICONS.soundOn : ICONS.soundOff;
    $("soundToggleBtn").classList.toggle("active", Boolean(cfg.soundEnabled));
    $("pinBtn").classList.toggle("active", Boolean(cfg.alwaysOnTop));
  }

  function buildConversations() {
    const map = new Map();
    for (const m of state.messages) {
      const key = convoKey(m);
      const isRoom = Boolean(m.isChatroom || m.isGroupchat || m.room);
      const existing = map.get(key);
      if (!existing) {
        map.set(key, {
          key,
          title: convoTitle(m),
          group: m.peerGroup || (isRoom ? "Chatroom" : ""),
          isRoom,
          hasFiles: Boolean(m.isFile),
          count: 1,
          lastMsg: m,
        });
      } else {
        existing.count++;
        existing.lastMsg = m;
        if (m.isFile) existing.hasFiles = true;
        if (!existing.group && m.peerGroup) existing.group = m.peerGroup;
      }
    }
    return [...map.values()].reverse();
  }

  function renderStatus() {
    const s = state.status || {};
    $("versionBadge").textContent = "v" + (s.version || "0.2.0").replace(/^v/, "");
    $("tableBadge").textContent = s.activeTable || "—";
    $("statusDot").classList.toggle("connected", Boolean(s.connected));
    $("statusDot").title = s.connected ? `Connected · ${s.profileDir}` : "Disconnected";

    if (s.error) {
      $("statusSub").textContent = "Waiting for OMLog.db3";
      $("errorBanner").textContent = s.error;
      $("errorBanner").classList.remove("hidden");
      $("syncIndicator").style.background = "var(--warn)";
    } else {
      const folder = s.profileDir ? s.profileDir.split(/[\\/]/).pop() : "Local";
      $("statusSub").textContent = `${folder} · Live`;
      $("errorBanner").classList.add("hidden");
      $("syncIndicator").style.background = "var(--ok)";
      $("footerInfo").textContent = `Live synced with ${folder} · Last update ${s.lastSync || "--"}`;
    }
  }

  function renderSidebar() {
    const q = state.search.trim().toLowerCase();
    const convos = buildConversations();

    const lastOverall = state.messages[state.messages.length - 1];
    $("streamCount").textContent = state.messages.length;
    if (lastOverall) {
      $("streamTime").textContent = formatShortStamp(lastOverall.date, lastOverall.time);
      const preview = cleanBody(lastOverall) || (lastOverall.isFile ? lastOverall.fileName : "");
      $("streamPreview").textContent = `${lastOverall.from}: ${preview}`;
    }
    $("liveStreamBtn").classList.toggle("active", state.activeConvo === "__stream__");

    const filtered = convos.filter((c) => {
      if (state.tab === "dms" && c.isRoom) return false;
      if (state.tab === "rooms" && !c.isRoom) return false;
      if (state.tab === "files" && !c.hasFiles) return false;
      if (!q) return true;
      const body = cleanBody(c.lastMsg).toLowerCase();
      return c.title.toLowerCase().includes(q) || body.includes(q);
    });

    if (!filtered.length) {
      $("convoList").innerHTML = `<div style="padding:14px 10px;font-size:12px;color:var(--text-3);text-align:center;">No matching conversations</div>`;
      return;
    }

    $("convoList").innerHTML = filtered
      .map((c) => {
        const [fg, bg] = hashColor(c.title);
        const unread = state.unreadByConvo.get(c.key) || 0;
        const m = c.lastMsg;
        let preview = cleanBody(m);
        if (!preview && m.isFile) preview = `File: ${m.fileName || "Attachment"}`;
        if (m.isOutgoing && !c.isRoom) preview = `You: ${preview}`;
        else if (c.isRoom && m.from) preview = `${m.from}: ${preview}`;

        const avContent = c.isRoom ? ICONS.hash : esc(initials(c.title));
        const badgeHtml =
          unread > 0
            ? `<span class="badge">${unread}</span>`
            : "";

        return `
          <button class="convo-row ${state.activeConvo === c.key ? "active" : ""}" data-convo="${esc(c.key)}">
            <div class="avatar" style="color:${fg};background:${bg}">${avContent}</div>
            <div class="convo-main">
              <div class="convo-top">
                <span class="convo-title">${esc(c.title)}</span>
                <span class="convo-time">${esc(formatShortStamp(m.date, m.time))}</span>
              </div>
              <div class="convo-bottom">
                <span class="convo-preview">${esc(preview || "—")}</span>
                ${badgeHtml}
              </div>
            </div>
          </button>`;
      })
      .join("");
  }

  function getVisibleMessages() {
    const q = state.search.trim().toLowerCase();
    return state.messages.filter((m) => {
      if (state.activeConvo !== "__stream__") {
        if (convoKey(m) !== state.activeConvo) return false;
      } else {
        const isRoom = Boolean(m.isChatroom || m.isGroupchat || m.room);
        if (state.tab === "dms" && isRoom) return false;
        if (state.tab === "rooms" && !isRoom) return false;
        if (state.tab === "files" && !m.isFile) return false;
      }
      if (q) {
        const hay = `${m.from} ${m.to} ${m.peerName} ${m.room} ${m.subject} ${m.fileName} ${cleanBody(m)}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }

  function renderHeader(visible) {
    if (state.activeConvo === "__stream__") {
      $("headerAvatar").style.color = "var(--accent)";
      $("headerAvatar").style.background = "color-mix(in srgb, var(--accent) 16%, var(--surface))";
      $("headerAvatar").innerHTML = ICONS.stream;
      $("headerTitle").textContent = "Live Stream";
      $("headerSubtitle").textContent = "All recent messages across contacts and rooms";
      $("footerCount").textContent = `${visible.length} messages`;
      return;
    }

    const convos = buildConversations();
    const cur = convos.find((c) => c.key === state.activeConvo);
    if (!cur) return;

    const [fg, bg] = hashColor(cur.title);
    $("headerAvatar").style.color = fg;
    $("headerAvatar").style.background = bg;
    $("headerAvatar").innerHTML = cur.isRoom ? ICONS.hash : esc(initials(cur.title));
    $("headerTitle").textContent = cur.title;
    $("headerSubtitle").textContent = cur.group
      ? `${cur.group} · ${visible.length} messages`
      : `${cur.isRoom ? "Chatroom" : "Direct conversation"} · ${visible.length} messages`;
    $("footerCount").textContent = `${visible.length} messages`;
  }

  function isNearBottom() {
    const el = $("timeline");
    return el.scrollHeight - el.scrollTop - el.clientHeight < 90;
  }

  function scrollToBottom(smooth = false) {
    const el = $("timeline");
    el.scrollTo({ top: el.scrollHeight, behavior: smooth ? "smooth" : "auto" });
    state.pendingNewInView = 0;
    $("jumpBottomBtn").classList.add("hidden");
  }

  function hydrateInlineImages() {
    if (!state.config.showInlineImages || !api()) return;
    document.querySelectorAll("img[data-img-path]").forEach((img) => {
      const p = img.dataset.imgPath;
      if (!p) return;
      if (state.imageCache.has(p)) {
        const cached = state.imageCache.get(p);
        if (cached) img.src = cached;
        else img.closest(".img-preview-wrap")?.remove();
        return;
      }
      api()
        .GetImageDataURL(p)
        .then((dataUrl) => {
          state.imageCache.set(p, dataUrl);
          img.src = dataUrl;
        })
        .catch(() => {
          state.imageCache.set(p, null);
          img.closest(".img-preview-wrap")?.remove();
        });
    });
  }

  function renderTimeline(forceScrollBottom = false) {
    const wasAtBottom = forceScrollBottom || isNearBottom();
    const visible = getVisibleMessages();
    renderHeader(visible);

    if (!visible.length) {
      $("timeline").innerHTML = `
        <div class="empty-state">
          <h3>No messages to show</h3>
          <p>Keep Output Messenger logged in and minimized — incoming chats appear here automatically.</p>
        </div>`;
      return;
    }

    const isStream = state.activeConvo === "__stream__";
    let html = '<div class="timeline-inner">';
    let lastDay = "";
    let prev = null;

    for (let i = 0; i < visible.length; i++) {
      const m = visible[i];
      const day = normalizeDateStr(m.date);
      if (day && day !== lastDay) {
        html += `<div class="day-divider">${esc(formatDayLabel(day))}</div>`;
        lastDay = day;
        prev = null;
      }

      const prevMin = prev ? parseMinutes(prev.time) : null;
      const curMin = parseMinutes(m.time);
      const sameConvo = prev && convoKey(prev) === convoKey(m);
      const sameSender =
        prev &&
        sameConvo &&
        prev.from === m.from &&
        prev.isOutgoing === m.isOutgoing &&
        !m.isAnnouncement &&
        !prev.isAnnouncement &&
        prevMin !== null &&
        curMin !== null &&
        Math.abs(curMin - prevMin) <= 5;

      const freshKey = `${m.table}:${m.logId}`;
      const isFresh = state.freshIds.has(freshKey);
      const [fg, bg] = hashColor(m.from);
      const text = cleanBody(m);
      const clock = formatClock(m.time);

      const groupCls = [
        "msg-group",
        sameSender ? "tight" : "",
        m.isOutgoing && !isStream ? "outgoing" : "",
      ]
        .filter(Boolean)
        .join(" ");

      const bubbleCls = [
        "bubble",
        m.isAnnouncement ? "announcement" : "",
        isFresh ? "fresh" : "",
      ]
        .filter(Boolean)
        .join(" ");

      const avatarHtml = sameSender
        ? ""
        : `<div class="msg-avatar" style="color:${fg};background:${bg}">${esc(initials(m.from))}</div>`;

      let contextPill = "";
      if (isStream) {
        const cTitle = convoTitle(m);
        if (m.room || m.isChatroom || m.isGroupchat) {
          contextPill = `<span class="msg-context-pill" data-jump-convo="${esc(convoKey(m))}"># ${esc(cTitle)}</span>`;
        } else if (m.isOutgoing && cTitle && cTitle !== m.from) {
          contextPill = `<span class="msg-context-pill" data-jump-convo="${esc(convoKey(m))}">to ${esc(cTitle)}</span>`;
        }
      }

      const metaHtml = sameSender
        ? ""
        : `<div class="msg-meta">
            <span class="msg-sender">${esc(m.isOutgoing && !isStream ? "You" : m.from)}</span>
            ${contextPill}
            <span>${esc(clock)}</span>
          </div>`;

      const subjectHtml =
        m.subject || m.isAnnouncement
          ? `<div class="msg-subject">${ICONS.megaphone}<span>${esc(m.subject || "Announcement")}</span></div>`
          : "";

      const bodyHtml = text
        ? `<div class="msg-text">${linkifyEscaped(text)}${m.isEdit ? '<span class="edited-tag">(edited)</span>' : ""}</div>`
        : "";

      let fileHtml = "";
      if (m.isFile || m.filePath) {
        const fname = m.fileName || (m.filePath ? m.filePath.split(/[\\/]/).pop() : "Attachment");
        if (state.config.showInlineImages && m.filePath && isImagePath(m.filePath)) {
          fileHtml += `
            <div class="img-preview-wrap" data-open-file="${esc(m.filePath)}" title="Click to open image">
              <img class="img-preview" data-img-path="${esc(m.filePath)}" alt="${esc(fname)}" />
            </div>`;
        }
        fileHtml += `
          <div class="attach-card">
            <div class="attach-icon">${ICONS.file}</div>
            <div class="attach-info">
              <span class="attach-name" title="${esc(fname)}">${esc(fname)}</span>
              <span class="attach-sub">Local attachment</span>
            </div>
            ${m.filePath ? `<button class="attach-btn" data-reveal-file="${esc(m.filePath)}">Show</button>` : ""}
          </div>`;
      }

      html += `
        <div class="${groupCls}">
          <div class="msg-avatar-col">${avatarHtml}</div>
          <div class="msg-col">
            ${metaHtml}
            <div class="bubble-row">
              <div class="${bubbleCls}">
                ${subjectHtml}
                ${bodyHtml}
                ${fileHtml}
              </div>
              <div class="msg-actions">
                ${sameSender ? `<span class="hover-time">${esc(clock)}</span>` : ""}
                <button class="mini-action" data-copy="${esc(text || m.fileName)}" title="Copy text">${ICONS.copy}</button>
              </div>
            </div>
          </div>
        </div>`;

      prev = m;
    }

    html += "</div>";
    $("timeline").innerHTML = html;
    hydrateInlineImages();

    if (wasAtBottom) {
      scrollToBottom(false);
    }
  }

  function renderUpdatePill() {
    const u = state.update;
    if (u && u.hasUpdate) {
      $("updatePillText").textContent = `Update v${u.latestVersion} ready`;
      $("updatePill").classList.remove("hidden");
    } else {
      $("updatePill").classList.add("hidden");
    }
  }

  function renderAll(forceScrollBottom = false) {
    renderStatus();
    renderSidebar();
    renderTimeline(forceScrollBottom);
    renderUpdatePill();
  }

  function syncSettingsUI(cfg) {
    document.querySelectorAll("#themePicker .theme-card").forEach((b) =>
      b.classList.toggle("active", b.dataset.themeVal === cfg.theme)
    );
    document.querySelectorAll("#stylePicker button").forEach((b) =>
      b.classList.toggle("active", b.dataset.styleVal === cfg.chatStyle)
    );
    document.querySelectorAll("#densityPicker button").forEach((b) =>
      b.classList.toggle("active", b.dataset.densityVal === cfg.density)
    );
    document.querySelectorAll("#accentSwatches button").forEach((b) =>
      b.classList.toggle("active", b.dataset.color.toLowerCase() === (cfg.accent || "").toLowerCase())
    );
    $("accentInput").value = cfg.accent || "#638cff";
    $("fontSizeRange").value = cfg.fontSize || 14;
    $("fontSizeVal").textContent = (cfg.fontSize || 14) + "px";
    $("alwaysOnTopToggle").checked = Boolean(cfg.alwaysOnTop);
    $("inlineImagesToggle").checked = Boolean(cfg.showInlineImages);
    $("soundSettingToggle").checked = Boolean(cfg.soundEnabled);
    $("autoUpdateToggle").checked = Boolean(cfg.autoCheckUpdates);
  }

  function openSettings() {
    state.draftConfig = { ...state.config };
    syncSettingsUI(state.draftConfig);

    const opts = [
      `<option value="">Auto-detect latest profile</option>`,
      ...state.profiles.map(
        (p) => `<option value="${esc(p)}" ${state.draftConfig.profileDir === p ? "selected" : ""}>${esc(p)}</option>`
      ),
    ];
    $("profileSelect").innerHTML = opts.join("");
    $("profileCustomInput").value = state.profiles.includes(state.draftConfig.profileDir)
      ? ""
      : state.draftConfig.profileDir || "";

    $("settingsBackdrop").classList.remove("hidden");
  }

  function closeSettings(revert = true) {
    if (revert && state.draftConfig) {
      applyAppearance(state.config);
    }
    state.draftConfig = null;
    $("settingsBackdrop").classList.add("hidden");
  }

  async function showUpdateModal(forceCheck) {
    $("updateBackdrop").classList.remove("hidden");
    $("updateError").classList.add("hidden");
    $("updateProgressWrap").classList.add("hidden");
    $("installUpdateBtn").classList.add("hidden");
    $("installUpdateBtn").disabled = false;
    $("updateTitle").textContent = "Checking for Updates…";
    $("updateMeta").textContent = `Installed v${(state.status.version || "0.2.0").replace(/^v/, "")}`;
    $("updateNotes").textContent = "Contacting GitHub Releases…";

    let info = state.update;
    if (forceCheck || !info) {
      info = await api().CheckForUpdates();
      state.update = info;
      renderUpdatePill();
    }

    if (info.error) {
      $("updateTitle").textContent = "Update Check Failed";
      $("updateNotes").textContent = info.error;
      return;
    }

    if (info.hasUpdate) {
      $("updateTitle").textContent = `OM Receiver v${info.latestVersion}`;
      $("updateMeta").textContent = `Current v${info.currentVersion} → New v${info.latestVersion}`;
      $("updateNotes").textContent = info.releaseNotes || "New release ready to install.";
      if (info.downloadUrl) $("installUpdateBtn").classList.remove("hidden");
    } else {
      $("updateTitle").textContent = "You're Up to Date";
      $("updateMeta").textContent = `v${info.currentVersion} is the latest release`;
      $("updateNotes").textContent = info.releaseNotes || "No newer GitHub Release found.";
    }
  }

  function wireUI() {
    $("minBtn").onclick = () => api()?.MinimizeWindow();
    $("maxBtn").onclick = () => api()?.ToggleMaximizeWindow();
    $("closeBtn").onclick = () => api()?.CloseApp();

    $("refreshBtn").onclick = async () => {
      const data = await api().RefreshNow();
      hydrate(data, false);
    };

    $("soundToggleBtn").onclick = async () => {
      state.config.soundEnabled = !state.config.soundEnabled;
      applyAppearance(state.config);
      await api().SaveConfig(state.config);
    };

    $("pinBtn").onclick = async () => {
      state.config.alwaysOnTop = !state.config.alwaysOnTop;
      applyAppearance(state.config);
      await api().SaveConfig(state.config);
    };

    $("styleQuickBtn").onclick = async () => {
      state.config.chatStyle = state.config.chatStyle === "bubbles" ? "thread" : "bubbles";
      applyAppearance(state.config);
      await api().SaveConfig(state.config);
    };

    $("settingsBtn").onclick = openSettings;
    $("closeSettingsBtn").onclick = () => closeSettings(true);
    $("cancelSettingsBtn").onclick = () => closeSettings(true);
    $("settingsBackdrop").onclick = (e) => {
      if (e.target === $("settingsBackdrop")) closeSettings(true);
    };

    $("versionBtn").onclick = () => showUpdateModal(true);
    $("updatePill").onclick = () => showUpdateModal(false);
    $("closeUpdateBtn").onclick = () => $("updateBackdrop").classList.add("hidden");
    $("updateBackdrop").onclick = (e) => {
      if (e.target === $("updateBackdrop")) $("updateBackdrop").classList.add("hidden");
    };

    $("openReleaseBtn").onclick = () => {
      const url = (state.update && state.update.releaseUrl) || state.status.repoUrl;
      api()?.OpenExternalURL(url);
    };

    $("installUpdateBtn").onclick = async () => {
      if (!state.update || !state.update.downloadUrl) return;
      $("installUpdateBtn").disabled = true;
      $("updateError").classList.add("hidden");
      $("updateProgressWrap").classList.remove("hidden");
      $("updateProgressFill").style.width = "6%";
      $("updateProgressLabel").textContent = "Starting download…";
      try {
        await api().InstallUpdate(state.update.downloadUrl);
        $("updateProgressFill").style.width = "100%";
        $("updateProgressLabel").textContent = "Restarting with new version…";
      } catch (err) {
        $("updateError").textContent = String(err);
        $("updateError").classList.remove("hidden");
        $("installUpdateBtn").disabled = false;
      }
    };

    $("filterTabs").onclick = (e) => {
      const btn = e.target.closest(".tab-btn");
      if (!btn) return;
      state.tab = btn.dataset.tab;
      document.querySelectorAll("#filterTabs .tab-btn").forEach((b) =>
        b.classList.toggle("active", b === btn)
      );
      renderSidebar();
      if (state.activeConvo === "__stream__") renderTimeline(true);
    };

    $("liveStreamBtn").onclick = () => {
      state.activeConvo = "__stream__";
      renderSidebar();
      renderTimeline(true);
    };

    $("convoList").onclick = (e) => {
      const row = e.target.closest(".convo-row");
      if (!row) return;
      state.activeConvo = row.dataset.convo;
      state.unreadByConvo.delete(state.activeConvo);
      renderSidebar();
      renderTimeline(true);
    };

    $("searchInput").oninput = (e) => {
      state.search = e.target.value;
      renderSidebar();
      renderTimeline(false);
    };

    $("timeline").addEventListener("scroll", () => {
      if (isNearBottom()) {
        state.pendingNewInView = 0;
        $("jumpBottomBtn").classList.add("hidden");
      }
    });

    $("jumpBottomBtn").onclick = () => scrollToBottom(true);

    $("timeline").onclick = (e) => {
      const copyBtn = e.target.closest("[data-copy]");
      if (copyBtn) {
        navigator.clipboard?.writeText(copyBtn.dataset.copy || "").catch(() => {});
        copyBtn.innerHTML = ICONS.check;
        setTimeout(() => (copyBtn.innerHTML = ICONS.copy), 1100);
        return;
      }
      const revealBtn = e.target.closest("[data-reveal-file]");
      if (revealBtn) {
        api()?.OpenFileLocation(revealBtn.dataset.revealFile).catch(() => {});
        return;
      }
      const openImg = e.target.closest("[data-open-file]");
      if (openImg) {
        api()?.OpenFile(openImg.dataset.openFile).catch(() => {});
        return;
      }
      const jumpConvo = e.target.closest("[data-jump-convo]");
      if (jumpConvo) {
        state.activeConvo = jumpConvo.dataset.jumpConvo;
        state.unreadByConvo.delete(state.activeConvo);
        renderSidebar();
        renderTimeline(true);
        return;
      }
      const link = e.target.closest("a[data-ext-url]");
      if (link) {
        e.preventDefault();
        api()?.OpenExternalURL(link.dataset.extUrl);
      }
    };

    // Keyboard shortcuts
    window.addEventListener("keydown", (e) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        $("searchInput").focus();
        $("searchInput").select();
      } else if (e.key === "Escape") {
        if (!$("settingsBackdrop").classList.contains("hidden")) closeSettings(true);
        if (!$("updateBackdrop").classList.contains("hidden")) $("updateBackdrop").classList.add("hidden");
      }
    });

    // Settings live preview
    $("themePicker").onclick = (e) => {
      const btn = e.target.closest(".theme-card");
      if (!btn || !state.draftConfig) return;
      state.draftConfig.theme = btn.dataset.themeVal;
      syncSettingsUI(state.draftConfig);
      applyAppearance(state.draftConfig);
    };

    $("stylePicker").onclick = (e) => {
      const btn = e.target.closest("button");
      if (!btn || !state.draftConfig) return;
      state.draftConfig.chatStyle = btn.dataset.styleVal;
      syncSettingsUI(state.draftConfig);
      applyAppearance(state.draftConfig);
    };

    $("densityPicker").onclick = (e) => {
      const btn = e.target.closest("button");
      if (!btn || !state.draftConfig) return;
      state.draftConfig.density = btn.dataset.densityVal;
      syncSettingsUI(state.draftConfig);
      applyAppearance(state.draftConfig);
    };

    $("accentSwatches").onclick = (e) => {
      const btn = e.target.closest("button");
      if (!btn || !state.draftConfig) return;
      state.draftConfig.accent = btn.dataset.color;
      syncSettingsUI(state.draftConfig);
      applyAppearance(state.draftConfig);
    };

    $("accentInput").oninput = (e) => {
      if (!state.draftConfig) return;
      state.draftConfig.accent = e.target.value;
      syncSettingsUI(state.draftConfig);
      applyAppearance(state.draftConfig);
    };

    $("fontSizeRange").oninput = (e) => {
      if (!state.draftConfig) return;
      state.draftConfig.fontSize = Number(e.target.value);
      $("fontSizeVal").textContent = state.draftConfig.fontSize + "px";
      applyAppearance(state.draftConfig);
    };

    $("testSoundBtn").onclick = () => {
      const prev = state.config.soundEnabled;
      state.config.soundEnabled = true;
      playChime();
      state.config.soundEnabled = prev;
    };

    $("saveSettingsBtn").onclick = async () => {
      if (!state.draftConfig) return;
      const customPath = $("profileCustomInput").value.trim();
      state.draftConfig.profileDir = customPath || $("profileSelect").value;
      state.draftConfig.alwaysOnTop = $("alwaysOnTopToggle").checked;
      state.draftConfig.showInlineImages = $("inlineImagesToggle").checked;
      state.draftConfig.soundEnabled = $("soundSettingToggle").checked;
      state.draftConfig.autoCheckUpdates = $("autoUpdateToggle").checked;

      state.config = await api().SaveConfig(state.draftConfig);
      closeSettings(false);
      applyAppearance(state.config);
      const data = await api().GetBootstrap();
      hydrate(data, false);
    };
  }

  function hydrate(data, forceScrollBottom = true) {
    if (!data) return;
    state.status = data.status || state.status;
    state.config = { ...state.config, ...(data.config || {}) };
    state.messages = data.messages || [];
    state.profiles = data.profiles || [];
    if (data.update) state.update = data.update;
    applyAppearance(state.config);
    renderAll(forceScrollBottom);
  }

  function wireEvents() {
    if (!window.runtime || !window.runtime.EventsOn) return;

    window.runtime.EventsOn("om:message", (msg) => {
      if (!msg) return;
      state.messages.push(msg);
      if (state.messages.length > 800) state.messages.shift();

      const key = convoKey(msg);
      const freshKey = `${msg.table}:${msg.logId}`;
      state.freshIds.add(freshKey);
      setTimeout(() => state.freshIds.delete(freshKey), 2500);

      if (state.activeConvo !== "__stream__" && state.activeConvo !== key && !msg.isOutgoing) {
        state.unreadByConvo.set(key, (state.unreadByConvo.get(key) || 0) + 1);
      }

      if (!msg.isOutgoing) {
        playChime();
      }

      const atBottom = isNearBottom();
      renderSidebar();
      renderTimeline(false);

      if ((state.activeConvo === "__stream__" || state.activeConvo === key) && !atBottom) {
        state.pendingNewInView++;
        $("jumpLabel").textContent = `${state.pendingNewInView} new message${state.pendingNewInView > 1 ? "s" : ""}`;
        $("jumpBottomBtn").classList.remove("hidden");
      }
    });

    window.runtime.EventsOn("om:status", (status) => {
      state.status = status;
      renderStatus();
    });

    window.runtime.EventsOn("update:available", (info) => {
      state.update = info;
      renderUpdatePill();
    });

    window.runtime.EventsOn("update:progress", (p) => {
      if (!p) return;
      const pct = Math.max(0, Math.min(100, Number(p.percent || 0)));
      $("updateProgressFill").style.width = pct + "%";
      $("updateProgressLabel").textContent = `Downloading update… ${pct}%`;
    });
  }

  async function init() {
    wireUI();
    try {
      const backend = await waitForWails();
      wireEvents();
      const data = await backend.GetBootstrap();
      hydrate(data, true);
    } catch (err) {
      $("errorBanner").textContent = String(err);
      $("errorBanner").classList.remove("hidden");
    }
  }

  window.addEventListener("DOMContentLoaded", init);
})();
