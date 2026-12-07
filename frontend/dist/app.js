(() => {
  const api = () => window.go.main.App;

  const state = {
    messages: [],
    config: {
      profileDir: "",
      theme: "midnight",
      accent: "#5b9cf6",
      density: "comfortable",
      fontSize: 14,
      alwaysOnTop: false,
      soundEnabled: true,
      alertTypes: [],
      autoCheckUpdates: true,
    },
    status: { version: "0.1.0", repoUrl: "" },
    profiles: [],
    update: null,
    view: "all",
    typeFilter: "",
    convoFilter: "",
    search: "",
    freshIds: new Set(),
  };

  const $ = (id) => document.getElementById(id);

  function esc(s) {
    return String(s ?? "").replace(/[&<>"']/g, (c) => ({
      "&": "&amp;",
      "<": "&lt;",
      ">": "&gt;",
      '"': "&quot;",
      "'": "&#39;",
    }[c]));
  }

  function cleanBody(m) {
    const raw = m.message || "";
    if (!m.isHtml && !/<[a-z][\s\S]*>/i.test(raw)) return raw;
    const withBreaks = raw.replace(/<br\s*\/?>/gi, "\n").replace(/<\/p>/gi, "\n");
    const doc = new DOMParser().parseFromString(withBreaks, "text/html");
    return (doc.body.textContent || raw).trim();
  }

  function initials(name) {
    const parts = String(name || "?").trim().split(/\s+/);
    if (parts.length >= 2) return (parts[0][0] + parts[1][0]).toUpperCase();
    return (parts[0] || "?").slice(0, 2).toUpperCase();
  }

  function convoKey(m) {
    if (m.room) return "room:" + m.room;
    if (m.isChatroom || m.isGroupchat) return "room:" + (m.groupChatKey || m.to || m.from);
    return "dm:" + (m.from || "Unknown");
  }

  function convoLabel(m) {
    if (m.room) return "# " + m.room;
    if (m.isChatroom || m.isGroupchat) return "# " + (m.groupChatKey || m.to || "Group");
    return m.from || "Unknown";
  }

  function playChime() {
    if (!state.config.soundEnabled) return;
    try {
      const ctx = new AudioContext();
      const now = ctx.currentTime;
      const osc = ctx.createOscillator();
      const gain = ctx.createGain();
      osc.type = "sine";
      osc.frequency.setValueAtTime(660, now);
      osc.frequency.exponentialRampToValueAtTime(880, now + 0.08);
      gain.gain.setValueAtTime(0.06, now);
      gain.gain.exponentialRampToValueAtTime(0.001, now + 0.22);
      osc.connect(gain).connect(ctx.destination);
      osc.start(now);
      osc.stop(now + 0.23);
    } catch (_) {}
  }

  function applyTheme(cfg) {
    document.documentElement.setAttribute("data-theme", cfg.theme || "midnight");
    document.documentElement.setAttribute("data-density", cfg.density || "comfortable");
    document.documentElement.style.setProperty("--accent", cfg.accent || "#5b9cf6");
    document.documentElement.style.setProperty("--font-size", (cfg.fontSize || 14) + "px");
    $("soundToggleBtn").textContent = "Sound: " + (cfg.soundEnabled ? "On" : "Off");
  }

  function renderStatus() {
    const s = state.status || {};
    $("versionBadge").textContent = "v" + (s.version || "0.1.0").replace(/^v/, "");
    $("tableBadge").textContent = s.activeTable || "No table";
    $("statusDot").classList.toggle("connected", Boolean(s.connected));
    $("statusDot").title = s.connected ? "Connected (" + s.profileDir + ")" : "Disconnected";

    if (s.error) {
      $("errorBanner").textContent = s.error;
      $("errorBanner").classList.remove("hidden");
      $("footerStatus").textContent = "Waiting for OMLog.db3...";
    } else {
      $("errorBanner").classList.add("hidden");
      const folder = s.profileDir ? s.profileDir.split(/[\\/]/).pop() : "";
      $("footerStatus").textContent = `Profile: ${folder} • Synced ${s.lastSync || "--"}`;
    }
  }

  function renderCountsAndFilters() {
    const msgs = state.messages;
    $("countAll").textContent = msgs.length;
    $("countDirect").textContent = msgs.filter((m) => !m.isChatroom && !m.isGroupchat && !m.isAnnouncement).length;
    $("countRooms").textContent = msgs.filter((m) => m.isChatroom || m.isGroupchat).length;
    $("countAnn").textContent = msgs.filter((m) => m.isAnnouncement).length;
    $("countFiles").textContent = msgs.filter((m) => m.isFile).length;

    const types = [...new Set(msgs.map((m) => m.type).filter(Boolean))].sort();
    const chipHtml = [
      `<button class="chip ${state.typeFilter === "" ? "active" : ""}" data-type="">All</button>`,
      ...types.map(
        (t) =>
          `<button class="chip ${state.typeFilter === t ? "active" : ""}" data-type="${esc(t)}">type:${esc(t)}</button>`
      ),
    ].join("");
    $("typeChips").innerHTML = chipHtml;

    const convoMap = new Map();
    for (let i = msgs.length - 1; i >= 0; i--) {
      const m = msgs[i];
      const key = convoKey(m);
      if (!convoMap.has(key)) {
        convoMap.set(key, { key, label: convoLabel(m), count: 1 });
      } else {
        convoMap.get(key).count++;
      }
    }
    const convoHtml = [...convoMap.values()]
      .slice(0, 40)
      .map(
        (c) => `
        <button class="convo-item ${state.convoFilter === c.key ? "active" : ""}" data-convo="${esc(c.key)}">
          <span class="convo-name">${esc(c.label)}</span>
          <span class="count">${c.count}</span>
        </button>`
      )
      .join("");
    $("convoList").innerHTML = convoHtml || `<div class="muted" style="padding:6px 8px;font-size:12px;">No conversations yet</div>`;
  }

  function renderFeed() {
    const q = state.search.trim().toLowerCase();
    const filtered = state.messages.filter((m) => {
      if (state.view === "direct" && (m.isChatroom || m.isGroupchat || m.isAnnouncement)) return false;
      if (state.view === "rooms" && !m.isChatroom && !m.isGroupchat) return false;
      if (state.view === "announcements" && !m.isAnnouncement) return false;
      if (state.view === "files" && !m.isFile) return false;
      if (state.typeFilter && m.type !== state.typeFilter) return false;
      if (state.convoFilter && convoKey(m) !== state.convoFilter) return false;
      if (q) {
        const hay = `${m.from} ${m.to} ${m.room} ${m.subject} ${m.fileName} ${cleanBody(m)}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });

    if (!filtered.length) {
      $("feed").innerHTML = `<div class="empty-state">No messages match the current filters.<br/>Keep Output Messenger running in the background — new messages appear here automatically.</div>`;
      return;
    }

    const html = filtered
      .slice()
      .reverse()
      .map((m) => {
        const isRoom = m.isChatroom || m.isGroupchat;
        const freshKey = `${m.table}:${m.logId}`;
        const classes = [
          "msg-card",
          isRoom ? "room" : "",
          m.isAnnouncement ? "announcement" : "",
          state.freshIds.has(freshKey) ? "fresh" : "",
        ]
          .filter(Boolean)
          .join(" ");

        const tags = [
          m.type ? `<span class="tag">type:${esc(m.type)}</span>` : "",
          m.room ? `<span class="tag room-tag"># ${esc(m.room)}</span>` : "",
          m.isEdit ? `<span class="tag">edited</span>` : "",
          m.isAnnouncement ? `<span class="tag ann-tag">announcement</span>` : "",
        ].join("");

        const fileBtn = m.isFile
          ? `<button class="msg-file" data-filepath="${esc(m.filePath)}">📎 ${esc(m.fileName || m.filePath || "Attachment")}</button>`
          : "";

        const subj = m.subject ? `<div class="msg-subject">${esc(m.subject)}</div>` : "";
        const toSpan = m.to && !isRoom ? `<span>→ ${esc(m.to)}</span>` : "";

        return `
          <article class="${classes}">
            <div class="msg-header">
              <span class="avatar">${esc(initials(m.from))}</span>
              <span class="sender">${esc(m.from)}</span>
              ${toSpan}
              ${tags}
              <span class="msg-time">${esc(m.date)} ${esc(m.time)}</span>
            </div>
            ${subj}
            <div class="msg-body">${esc(cleanBody(m))}</div>
            ${fileBtn}
          </article>`;
      })
      .join("");

    $("feed").innerHTML = html;
  }

  function renderAll() {
    renderStatus();
    renderCountsAndFilters();
    renderFeed();
    renderUpdatePill();
  }

  function renderUpdatePill() {
    const u = state.update;
    if (u && u.hasUpdate) {
      $("updatePill").textContent = `Update v${u.latestVersion} available`;
      $("updatePill").classList.remove("hidden");
    } else {
      $("updatePill").classList.add("hidden");
    }
  }

  function openSettings() {
    const c = state.config;
    document.querySelectorAll("#themePicker button").forEach((b) =>
      b.classList.toggle("active", b.dataset.themeVal === c.theme)
    );
    document.querySelectorAll("#densityPicker button").forEach((b) =>
      b.classList.toggle("active", b.dataset.densityVal === c.density)
    );
    $("accentInput").value = c.accent || "#5b9cf6";
    $("fontSizeRange").value = c.fontSize || 14;
    $("fontSizeVal").textContent = (c.fontSize || 14) + "px";
    $("alwaysOnTopToggle").checked = Boolean(c.alwaysOnTop);
    $("soundSettingToggle").checked = Boolean(c.soundEnabled);
    $("alertTypesInput").value = (c.alertTypes || []).join(", ");
    $("autoUpdateToggle").checked = Boolean(c.autoCheckUpdates);

    const opts = [
      `<option value="">Auto-detect latest profile</option>`,
      ...state.profiles.map(
        (p) => `<option value="${esc(p)}" ${c.profileDir === p ? "selected" : ""}>${esc(p)}</option>`
      ),
    ];
    $("profileSelect").innerHTML = opts.join("");
    $("profileCustomInput").value = state.profiles.includes(c.profileDir) ? "" : (c.profileDir || "");

    $("settingsBackdrop").classList.remove("hidden");
  }

  async function showUpdateModal(forceCheck) {
    $("updateBackdrop").classList.remove("hidden");
    $("updateError").classList.add("hidden");
    $("updateProgressWrap").classList.add("hidden");
    $("installUpdateBtn").classList.add("hidden");
    $("updateTitle").textContent = "Checking GitHub Releases...";
    $("updateMeta").textContent = "";
    $("updateNotes").textContent = "Fetching latest release metadata...";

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
      $("updateTitle").textContent = `Update Available: v${info.latestVersion}`;
      $("updateMeta").innerHTML = `<span>Current: v${esc(info.currentVersion)} → Latest: <strong>v${esc(info.latestVersion)}</strong></span>`;
      $("updateNotes").textContent = info.releaseNotes || "No release notes provided.";
      if (info.downloadUrl) {
        $("installUpdateBtn").classList.remove("hidden");
      }
    } else {
      $("updateTitle").textContent = "You're Up to Date";
      $("updateMeta").textContent = `Installed: v${info.currentVersion} • Latest: v${info.latestVersion || info.currentVersion}`;
      $("updateNotes").textContent = info.releaseNotes || "No newer GitHub Release found yet.";
    }
  }

  function wireUI() {
    $("minBtn").onclick = () => api().MinimizeWindow();
    $("maxBtn").onclick = () => api().ToggleMaximizeWindow();
    $("closeBtn").onclick = () => api().CloseApp();

    $("refreshBtn").onclick = async () => {
      const data = await api().RefreshNow();
      hydrate(data);
    };

    $("settingsBtn").onclick = openSettings;
    $("closeSettingsBtn").onclick = () => $("settingsBackdrop").classList.add("hidden");
    $("settingsBackdrop").onclick = (e) => {
      if (e.target === $("settingsBackdrop")) $("settingsBackdrop").classList.add("hidden");
    };

    $("checkUpdateBtn").onclick = () => showUpdateModal(true);
    $("updatePill").onclick = () => showUpdateModal(false);
    $("closeUpdateBtn").onclick = () => $("updateBackdrop").classList.add("hidden");
    $("updateBackdrop").onclick = (e) => {
      if (e.target === $("updateBackdrop")) $("updateBackdrop").classList.add("hidden");
    };

    $("openReleaseBtn").onclick = () => {
      const url = (state.update && state.update.releaseUrl) || state.status.repoUrl;
      api().OpenExternalURL(url);
    };

    $("installUpdateBtn").onclick = async () => {
      if (!state.update || !state.update.downloadUrl) return;
      $("installUpdateBtn").disabled = true;
      $("updateError").classList.add("hidden");
      $("updateProgressWrap").classList.remove("hidden");
      $("updateProgressFill").style.width = "5%";
      $("updateProgressLabel").textContent = "Starting download...";
      try {
        await api().InstallUpdate(state.update.downloadUrl);
        $("updateProgressFill").style.width = "100%";
        $("updateProgressLabel").textContent = "Restarting with new version...";
      } catch (err) {
        $("updateError").textContent = String(err);
        $("updateError").classList.remove("hidden");
        $("installUpdateBtn").disabled = false;
      }
    };

    document.querySelectorAll(".nav-btn").forEach((btn) => {
      btn.onclick = () => {
        document.querySelectorAll(".nav-btn").forEach((b) => b.classList.remove("active"));
        btn.classList.add("active");
        state.view = btn.dataset.view;
        renderFeed();
      };
    });

    $("typeChips").onclick = (e) => {
      const btn = e.target.closest(".chip");
      if (!btn) return;
      state.typeFilter = btn.dataset.type;
      renderCountsAndFilters();
      renderFeed();
    };

    $("convoList").onclick = (e) => {
      const btn = e.target.closest(".convo-item");
      if (!btn) return;
      const key = btn.dataset.convo;
      state.convoFilter = state.convoFilter === key ? "" : key;
      renderCountsAndFilters();
      renderFeed();
    };

    $("searchInput").oninput = (e) => {
      state.search = e.target.value;
      renderFeed();
    };

    $("clearFiltersBtn").onclick = () => {
      state.view = "all";
      state.typeFilter = "";
      state.convoFilter = "";
      state.search = "";
      $("searchInput").value = "";
      document.querySelectorAll(".nav-btn").forEach((b) =>
        b.classList.toggle("active", b.dataset.view === "all")
      );
      renderCountsAndFilters();
      renderFeed();
    };

    $("soundToggleBtn").onclick = async () => {
      state.config.soundEnabled = !state.config.soundEnabled;
      applyTheme(state.config);
      await api().SaveConfig(state.config);
    };

    $("feed").onclick = (e) => {
      const fileBtn = e.target.closest(".msg-file");
      if (fileBtn && fileBtn.dataset.filepath) {
        api().OpenFileLocation(fileBtn.dataset.filepath).catch(() => {});
      }
    };

    $("themePicker").onclick = (e) => {
      const btn = e.target.closest("button");
      if (!btn) return;
      state.config.theme = btn.dataset.themeVal;
      document.querySelectorAll("#themePicker button").forEach((b) =>
        b.classList.toggle("active", b === btn)
      );
      applyTheme(state.config);
    };

    $("densityPicker").onclick = (e) => {
      const btn = e.target.closest("button");
      if (!btn) return;
      state.config.density = btn.dataset.densityVal;
      document.querySelectorAll("#densityPicker button").forEach((b) =>
        b.classList.toggle("active", b === btn)
      );
      applyTheme(state.config);
    };

    $("accentInput").oninput = (e) => {
      state.config.accent = e.target.value;
      applyTheme(state.config);
    };

    $("accentSwatches").onclick = (e) => {
      const btn = e.target.closest("button");
      if (!btn) return;
      state.config.accent = btn.dataset.color;
      $("accentInput").value = btn.dataset.color;
      applyTheme(state.config);
    };

    $("fontSizeRange").oninput = (e) => {
      state.config.fontSize = Number(e.target.value);
      $("fontSizeVal").textContent = state.config.fontSize + "px";
      applyTheme(state.config);
    };

    $("testSoundBtn").onclick = () => {
      const prev = state.config.soundEnabled;
      state.config.soundEnabled = true;
      playChime();
      state.config.soundEnabled = prev;
    };

    $("saveSettingsBtn").onclick = async () => {
      const customPath = $("profileCustomInput").value.trim();
      state.config.profileDir = customPath || $("profileSelect").value;
      state.config.alwaysOnTop = $("alwaysOnTopToggle").checked;
      state.config.soundEnabled = $("soundSettingToggle").checked;
      state.config.autoCheckUpdates = $("autoUpdateToggle").checked;
      state.config.alertTypes = $("alertTypesInput")
        .value.split(",")
        .map((s) => s.trim())
        .filter(Boolean);

      state.config = await api().SaveConfig(state.config);
      applyTheme(state.config);
      $("settingsBackdrop").classList.add("hidden");
      const data = await api().GetBootstrap();
      hydrate(data);
    };
  }

  function hydrate(data) {
    if (!data) return;
    state.status = data.status || state.status;
    state.config = data.config || state.config;
    state.messages = data.messages || [];
    state.profiles = data.profiles || [];
    if (data.update) state.update = data.update;
    applyTheme(state.config);
    renderAll();
  }

  function wireEvents() {
    if (!window.runtime || !window.runtime.EventsOn) return;

    window.runtime.EventsOn("om:message", (msg) => {
      if (!msg) return;
      state.messages.push(msg);
      if (state.messages.length > 500) state.messages.shift();

      const freshKey = `${msg.table}:${msg.logId}`;
      state.freshIds.add(freshKey);
      setTimeout(() => state.freshIds.delete(freshKey), 2500);

      const allowed = state.config.alertTypes || [];
      if (allowed.length === 0 || allowed.includes(msg.type)) {
        playChime();
      }
      renderCountsAndFilters();
      renderFeed();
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
      $("updateProgressLabel").textContent = `Downloading update... ${pct}%`;
    });
  }

  async function init() {
    wireUI();
    wireEvents();
    const data = await api().GetBootstrap();
    hydrate(data);
  }

  window.addEventListener("DOMContentLoaded", init);
})();
