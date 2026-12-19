// Forge BBS in the browser. Every page works without this file; it adds
// what the terminal has: the page keeps itself current, chat sends without
// a reload, and @ offers names.
(function () {
  "use strict";

  var body = document.body;
  var myRooms = (body.dataset.rooms || "").split(" ").filter(Boolean);
  var thisRoom = body.dataset.room || "";

  // ------------------------------------------------------------ live parts
  //
  // The server sends one line per change: what kind, and which thread or
  // room. A part of the page that cares says so in data-live ("thread",
  // "thread:12", "chat:lobby", "presence"). When something it cares about
  // changes, the page is fetched again and that part is swapped in.

  var stale = false;
  var timer = null;
  var busy = false;

  function topics(e) {
    var out = [e.kind];
    if (e.kind === "thread" && e.thread) out.push("thread:" + e.thread);
    if (e.kind === "chat" && e.room) out.push("chat:" + e.room);
    return out;
  }

  function cares(el, list) {
    var want = (el.dataset.live || "").split(" ");
    return list.some(function (t) { return want.indexOf(t) !== -1; });
  }

  function onEvent(e) {
    var list = topics(e);
    var parts = document.querySelectorAll("[data-live][id]");
    for (var i = 0; i < parts.length; i++) {
      if (cares(parts[i], list)) {
        parts[i].dataset.stale = "1";
        stale = true;
      }
    }
    if (e.kind === "chat" && !e.mine && e.room !== thisRoom && myRooms.indexOf(e.room) !== -1) {
      bump(e.room);
    }
    if (stale) soon();
  }

  function soon() {
    if (document.hidden) return; // caught up when the tab is looked at again
    clearTimeout(timer);
    timer = setTimeout(refresh, 150);
  }

  function refresh() {
    if (busy) { soon(); return; }
    var parts = Array.prototype.slice.call(document.querySelectorAll("[data-live][data-stale]"));
    stale = false;
    if (!parts.length) return;
    parts.forEach(function (el) { delete el.dataset.stale; });
    busy = true;
    fetch(location.href, { credentials: "same-origin", headers: { "X-Requested-With": "fetch" } })
      .then(function (res) { return res.ok ? res.text() : null; })
      .then(function (html) {
        if (!html) return;
        var doc = new DOMParser().parseFromString(html, "text/html");
        parts.forEach(function (el) {
          var fresh = doc.getElementById(el.id);
          if (fresh) swap(el, fresh);
        });
      })
      .catch(function () { /* offline or signed out: the next event tries again */ })
      .then(function () { busy = false; });
  }

  // swap replaces a part's contents, keeping what the reader was doing:
  // ticked messages stay ticked, and a chat that was scrolled to the latest
  // message stays there.
  function swap(el, fresh) {
    var ticked = {};
    el.querySelectorAll("input[type=checkbox]:checked").forEach(function (box) { ticked[box.value] = true; });
    var atEnd = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
    el.innerHTML = fresh.innerHTML;
    el.querySelectorAll("input[type=checkbox]").forEach(function (box) { if (ticked[box.value]) box.checked = true; });
    localClocks(el);
    if ("stick" in el.dataset && atEnd) el.scrollTop = el.scrollHeight;
  }

  document.addEventListener("visibilitychange", function () {
    if (!document.hidden && stale) soon();
  });

  if (window.EventSource) {
    var stream = new EventSource("/events");
    stream.onmessage = function (msg) {
      try { onEvent(JSON.parse(msg.data)); } catch (err) { /* not ours */ }
    };
  }

  // ------------------------------------------------------------ chat counts
  //
  // Messages in rooms that are not on screen are counted here, per tab, the
  // way a terminal session counts them.

  function counts() {
    try { return JSON.parse(sessionStorage.getItem("bbs-chat") || "{}"); } catch (err) { return {}; }
  }
  function save(c) {
    try { sessionStorage.setItem("bbs-chat", JSON.stringify(c)); } catch (err) { /* private mode */ }
  }
  function bump(room) {
    var c = counts();
    c[room] = (c[room] || 0) + 1;
    save(c);
    drawCounts();
  }
  function drawCounts() {
    var c = counts();
    var total = 0;
    myRooms.forEach(function (r) { total += c[r] || 0; });
    var tab = document.getElementById("chat-count");
    if (tab) {
      tab.textContent = total ? String(total) : "";
      tab.hidden = !total;
    }
    document.querySelectorAll("[data-room-count]").forEach(function (el) {
      var n = c[el.dataset.roomCount] || 0;
      el.textContent = n ? String(n) : "";
      el.hidden = !n;
    });
  }
  if (thisRoom) {
    var seen = counts();
    delete seen[thisRoom];
    save(seen);
  }
  drawCounts();

  // ------------------------------------------------------------------ chat

  // Chat times are sent in UTC and shown in the reader's own time.
  function localClocks(root) {
    root.querySelectorAll("time[data-clock]").forEach(function (t) {
      var d = new Date(t.getAttribute("datetime"));
      if (isNaN(d)) return;
      t.textContent = ("0" + d.getHours()).slice(-2) + ":" + ("0" + d.getMinutes()).slice(-2);
    });
  }
  localClocks(document);

  var msgs = document.getElementById("msgs");
  if (msgs) msgs.scrollTop = msgs.scrollHeight;

  var say = document.getElementById("say");
  if (say) {
    say.addEventListener("submit", function (ev) {
      ev.preventDefault();
      var input = say.elements.body;
      var text = input.value.trim();
      if (!text) return;
      input.value = "";
      fetch(say.action, {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/x-www-form-urlencoded", "X-Requested-With": "fetch" },
        body: "body=" + encodeURIComponent(text)
      }).then(function (res) {
        if (!res.ok) throw new Error("not sent");
        if (msgs) { msgs.dataset.stale = "1"; msgs.scrollTop = msgs.scrollHeight; }
        stale = true;
        soon();
      }).catch(function () {
        // Put it back so nothing typed is lost.
        if (!input.value) input.value = text;
      });
    });
  }

  // --------------------------------------------------------------- replies
  //
  // "reply" under a reply points the one reply box at it, without a reload.

  var replyForm = document.getElementById("reply");
  if (replyForm) {
    var note = document.getElementById("replying");
    var who = document.getElementById("replying-to");
    var aim = function (id, handle) {
      replyForm.elements.parent.value = id || "";
      who.textContent = handle ? "@" + handle : "";
      note.hidden = !id;
      replyForm.scrollIntoView({ block: "center" });
      replyForm.elements.body.focus({ preventScroll: true });
    };
    document.addEventListener("click", function (ev) {
      var link = ev.target.closest && ev.target.closest("a[data-reply]");
      if (link) {
        ev.preventDefault();
        aim(link.dataset.reply, link.dataset.handle);
      } else if (ev.target.id === "reply-cancel") {
        ev.preventDefault();
        aim("", "");
      }
    });
  }

  // -------------------------------------------------------------- mentions
  //
  // Type @ and the first few matching members are offered, people in the
  // thread or room first. Tab or enter picks, the arrows choose, esc closes.

  var atWord = /(^|[^A-Za-z0-9._@-])@([A-Za-z0-9._-]*)$/;

  function mentionable(field) {
    var list = document.createElement("ul");
    list.className = "mention-list";
    list.setAttribute("role", "listbox");
    list.hidden = true;
    var inChat = field.closest(".say");
    if (inChat) inChat.before(list); else field.after(list);

    var matches = [];
    var sel = 0;
    var closedAt = -1; // where the @ was when esc was pressed
    var asked = 0;

    function word() {
      var upTo = field.value.slice(0, field.selectionStart);
      var m = atWord.exec(upTo);
      if (!m) return null;
      return { start: upTo.length - m[2].length - 1, query: m[2] };
    }

    function close() { matches = []; list.hidden = true; list.textContent = ""; }

    function draw() {
      list.textContent = "";
      matches.forEach(function (m, i) {
        var li = document.createElement("li");
        li.setAttribute("role", "option");
        li.setAttribute("aria-selected", i === sel ? "true" : "false");
        li.textContent = "@" + m.handle;
        if (m.name && m.name.toLowerCase() !== m.handle) {
          var name = document.createElement("span");
          name.textContent = " " + m.name;
          li.appendChild(name);
        }
        li.addEventListener("mousedown", function (ev) { ev.preventDefault(); pick(m); });
        list.appendChild(li);
      });
      list.hidden = !matches.length;
    }

    function track() {
      var w = word();
      if (!w) { closedAt = -1; close(); return; }
      if (w.start === closedAt) { close(); return; }
      var url = "/handles?q=" + encodeURIComponent(w.query);
      if (field.dataset.thread) url += "&thread=" + encodeURIComponent(field.dataset.thread);
      if (field.dataset.room) url += "&room=" + encodeURIComponent(field.dataset.room);
      var mine = ++asked;
      fetch(url, { credentials: "same-origin" })
        .then(function (res) { return res.ok ? res.json() : []; })
        .then(function (found) {
          if (mine !== asked) return; // an answer to an older keystroke
          // Already typed in full: nothing left to offer.
          if (found.length === 1 && found[0].handle === w.query.toLowerCase()) found = [];
          matches = found;
          sel = Math.min(sel, Math.max(matches.length - 1, 0));
          draw();
        })
        .catch(close);
    }

    function pick(m) {
      var w = word();
      if (!w) return;
      var end = field.selectionStart;
      var text = m.handle + (field.value.charAt(end) === " " ? "" : " ");
      field.value = field.value.slice(0, w.start + 1) + text + field.value.slice(end);
      var caret = w.start + 1 + text.length;
      field.setSelectionRange(caret, caret);
      close();
      field.focus();
    }

    field.addEventListener("input", function () { sel = 0; track(); });
    field.addEventListener("click", track);
    field.addEventListener("blur", function () { setTimeout(close, 100); });
    field.addEventListener("keydown", function (ev) {
      if (list.hidden || !matches.length) return;
      switch (ev.key) {
        case "ArrowDown": sel = (sel + 1) % matches.length; draw(); break;
        case "ArrowUp": sel = (sel + matches.length - 1) % matches.length; draw(); break;
        case "Tab": case "Enter": pick(matches[sel]); break;
        case "Escape": var w = word(); closedAt = w ? w.start : -1; close(); break;
        default: return;
      }
      ev.preventDefault();
    });
  }

  document.querySelectorAll("[data-mention]").forEach(mentionable);
})();
