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
  var keys = null; // the keyboard layer, set up at the end of this file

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
    if (e.kind === "thread" && !e.mine) checkNotes();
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
    if (keys) keys.redraw();
  }

  document.addEventListener("visibilitychange", function () {
    if (!document.hidden && stale) soon();
  });

  if (window.EventSource) {
    var stream = new EventSource("/events");
    stream.onmessage = function (msg) {
      try { onEvent(JSON.parse(msg.data)); } catch (err) { /* not ours */ }
    };
    // Also on every (re)connection: whatever arrived while the page was
    // loading, or the machine was asleep, is found then.
    stream.onopen = function () { checkNotes(); };
  }

  // ------------------------------------------------------------ desktop app
  //
  // Inside the desktop app (desktop/ in this repository) a reply to you or
  // an @mention raises a notification, and a link to another site opens in
  // your browser. In a browser tab none of this runs.
  //
  // What counts as news is what the notifications page lists. When a thread
  // changes, that page is read again and its unread rows are compared with
  // the ones already announced, which are remembered across restarts.

  var inApp = !!window.__FORGE_DESKTOP__;
  var checking = false;
  var checkAgain = false;
  var asked = false;

  function announced() {
    try { return JSON.parse(localStorage.getItem("bbs-announced")); } catch (err) { return null; }
  }

  function checkNotes() {
    if (!inApp || !window.Notification) return;
    if (checking) { checkAgain = true; return; }
    if (!asked && Notification.permission === "default") {
      asked = true;
      try { Notification.requestPermission(); } catch (err) { /* asked next time */ }
    }
    checking = true;
    fetch("/notifications", { credentials: "same-origin", headers: { "X-Requested-With": "fetch" } })
      .then(function (res) { return res.ok ? res.text() : null; })
      .then(function (html) {
        if (!html) return;
        var doc = new DOMParser().parseFromString(html, "text/html");
        if (!doc.getElementById("list")) return; // not the list: signed out, or an error page
        var before = announced();
        var now = {};
        var fresh = [];
        doc.querySelectorAll("#list a.row.unread").forEach(function (a) {
          var thread = (a.getAttribute("href") || "").split("#")[0];
          var time = a.querySelector("time");
          var at = time ? time.getAttribute("datetime") : "";
          now[thread] = at;
          // The first run only takes stock: what is already waiting is on
          // the page, and is not news.
          if (!before || before[thread] === at) return;
          if (location.pathname === thread && document.hasFocus()) return; // being read right now
          var title = a.querySelector(".title");
          if (title) {
            title = title.cloneNode(true);
            title.querySelectorAll(".sr").forEach(function (el) { el.remove(); });
          }
          var meta = a.querySelector(".meta");
          fresh.push({ title: title ? title.textContent.trim() : "Forge BBS", body: meta ? meta.textContent.trim() : "" });
        });
        try { localStorage.setItem("bbs-announced", JSON.stringify(now)); } catch (err) { /* private mode */ }
        if (fresh.length > 3) {
          // Back after a while: one line, not a pile.
          new Notification("Forge BBS", { body: fresh.length + " posts have something new for you" });
        } else {
          fresh.forEach(function (n) { new Notification(n.title, { body: n.body }); });
        }
      })
      .catch(function () { /* offline: the next event tries again */ })
      .then(function () {
        checking = false;
        if (checkAgain) { checkAgain = false; checkNotes(); }
      });
  }

  if (inApp) {
    // The app's window is for the BBS. A link to anywhere else is marked to
    // open outside it, which the app does in the member's own browser.
    // Sign-in and the account page stay inside: they are part of getting in.
    document.addEventListener("click", function (e) {
      var a = e.target && e.target.closest ? e.target.closest("a[href]") : null;
      if (!a || a.host === location.host || "inApp" in a.dataset) return;
      if (a.protocol !== "http:" && a.protocol !== "https:") return;
      a.target = "_blank";
    }, true);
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

  // The input does not take the keyboard when a room opens, so 1 2 3 and
  // j k still work there. Enter puts the cursor in it and esc takes it out.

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

  // ------------------------------------------------------------------ keys
  //
  // The terminal's keys, where a browser lets a page have them: j and k move
  // a cursor, enter opens what it is on, the same letters do the same
  // things, 1 2 3 switch tabs and ? lists them all. The browser keeps a few
  // for itself (ctrl+n, ctrl+t), so those two are not here.
  //
  // Two more ways in, both listing only what the screen you are on can do:
  // ":" is a command line as in vim (:w saves, :q goes back, :b general
  // opens a board), and ctrl+k (cmd+k on a Mac) searches the same commands
  // by what they are called.

  keys = (function () {
    var $ = function (sel, root) { return (root || document).querySelector(sel); };
    var $$ = function (sel, root) { return Array.prototype.slice.call((root || document).querySelectorAll(sel)); };

    var screen =
      $(".chat") ? "chat" :
      $("#posts") ? "thread" :
      $("#boards") ? "boards" :
      $("#list") ? "list" :
      $("#people") || $(".filter") ? "people" :
      $(".facts") ? "person" :
      $("form.compose") ? "form" : "other";

    var side = $("#side");
    var region = "main"; // or "side": the left column of the posts tab
    var at = { main: null, side: null }; // which item the cursor is on
    var help = null;
    var mac = /Mac|iPhone|iPad/.test(navigator.platform || "");
    var mod = mac ? "cmd" : "ctrl";

    function typing(el) {
      if (!el || el === document.body) return false;
      if (el.tagName === "TEXTAREA" || el.tagName === "SELECT" || el.isContentEditable) return true;
      return el.tagName === "INPUT" && !/^(checkbox|radio|button|submit)$/.test(el.type);
    }

    // items are what the cursor can be on, top to bottom.
    function items() {
      if (region === "side" && side) return $$(".side-row", side);
      switch (screen) {
        case "list": return $$("#list .row");
        case "boards": return $$("#boards tbody tr");
        case "thread": return $$("#posts .post");
        case "people": return $$("#people tbody tr");
      }
      return [];
    }

    // name is how an item is found again after the page refreshes itself.
    function name(el) {
      if (el.id) return "#" + el.id;
      var link = el.tagName === "A" ? el : $("a", el);
      return link ? link.getAttribute("href") : "";
    }
    function link(el) { return el && (el.tagName === "A" ? el : $("a", el)); }

    function current() {
      var all = items();
      for (var i = 0; i < all.length; i++) if (name(all[i]) === at[region]) return all[i];
      return null;
    }

    function redraw() {
      $$(".kcur").forEach(function (el) { el.classList.remove("kcur"); });
      var all = items();
      if (!all.length) { hints(); return; }
      var cur = current();
      if (!cur) {
        cur = all[0];
        if (region === "side") cur = $(".side-row.here", side) || cur;
        if (screen === "thread" && region === "main" && location.hash) cur = document.getElementById(location.hash.slice(1)) || cur;
        at[region] = name(cur);
      }
      cur.classList.add("kcur");
      hints();
    }

    function move(d, to) {
      var all = items();
      if (!all.length) return;
      var i = Math.max(all.indexOf(current()), 0);
      if (typeof to === "number") i = to; else i = to === "first" ? 0 : to === "last" ? all.length - 1 : i + d;
      i = Math.min(Math.max(i, 0), all.length - 1);
      at[region] = name(all[i]);
      redraw();
      all[i].scrollIntoView({ block: "nearest" });
    }

    function go(href) { if (href) location.href = href; }
    function open() { var l = link(current()); if (l) go(l.href); }
    function back() { var b = $("[data-back]"); if (b) go(b.href); return !!b; }

    // send posts a form the page does not have a button for.
    function send(action, fields) {
      var f = document.createElement("form");
      f.method = "post";
      f.action = action;
      Object.keys(fields).forEach(function (k) {
        var i = document.createElement("input");
        i.type = "hidden"; i.name = k; i.value = fields[k];
        f.appendChild(i);
      });
      document.body.appendChild(f);
      f.submit();
    }
    function submit(form) { if (form) { form.requestSubmit ? form.requestSubmit() : form.submit(); } return !!form; }

    // say is the terminal's one-line message under the top bar.
    function say(text) {
      var p = document.getElementById("key-say");
      if (!p) {
        p = document.createElement("p");
        p.id = "key-say"; p.className = "flash note"; p.setAttribute("role", "status");
        $(".bar").after(p);
      }
      p.textContent = text;
      clearTimeout(say.timer);
      say.timer = setTimeout(function () { p.remove(); }, 4000);
    }

    // ---- chat selection: v starts on the last message, k adds earlier ones

    function boxes() { return $$("#msgs input[type=checkbox]"); }
    function picked() { return boxes().filter(function (b) { return b.checked; }); }
    function selecting() { return screen === "chat" && picked().length > 0; }
    function unpick() {
      boxes().forEach(function (b) { b.checked = false; });
      var m = $("#msgs"); if (m) m.classList.remove("selecting");
    }
    function grow(d) {
      var all = boxes();
      var from = all.indexOf(picked()[0]);
      if (d < 0 && from > 0) { all[from - 1].checked = true; all[from - 1].scrollIntoView({ block: "nearest" }); }
      if (d > 0 && picked().length > 1) all[from].checked = false;
    }

    function room(d) {
      var rooms = $$(".rooms .side-row");
      var i = rooms.indexOf($(".rooms .side-row.here"));
      var next = rooms[Math.min(Math.max(i + d, 0), rooms.length - 1)];
      if (next && next !== rooms[i]) go(next.href);
    }

    // ---- what the keys do, by name, so the command line can do it too

    var MARK_OWN = "you cannot mark your own post helpful";
    var NOT_YOURS = "only the person who wrote the post can accept an answer, and not the opening post";
    var NO_BOARD = "a post starts on a board: pick one on the left, then n";

    function newPost() {
      var fresh = $('.actions a[href$="/new"]');
      if (fresh) go(fresh.href); else say(NO_BOARD);
    }
    function readAll() { send("/read", { scope: "all", "return": location.pathname }); }
    function reply(cur) { var a = cur && $("a[data-reply]", cur); if (a) a.click(); }
    function replyOP() { var a = $("#posts a[data-reply]"); if (a) a.click(); }
    function helpful(cur) { if (!submit(cur && $('form[action$="/helpful"]', cur))) say(MARK_OWN); }
    function accept(cur) { if (!submit(cur && $('form[action$="/answer"]', cur))) say(NOT_YOURS); }
    function type() { var box = $("#say-body"); if (box) box.focus(); }
    function select() {
      var all = boxes();
      if (!all.length) { say("nothing to select yet"); return; }
      all[all.length - 1].checked = true;
      $("#msgs").classList.add("selecting");
    }

    // saveForm is what "save" means from where the keyboard is: the form
    // being typed in, else the one this page is for, else a chat message
    // that is waiting to be sent.
    function saveForm(el) {
      var f = el && el.form;
      if (f && (f.classList.contains("compose") || f.id === "say")) return f;
      f = $("form.compose");
      if (f) return f;
      f = $("#say");
      return f && f.elements.body.value.trim() ? f : null;
    }

    // unsaved says whether leaving would lose something typed. A profile
    // starts filled in, so there it is a change that counts.
    function unsaved() {
      return $$("form.compose").some(function (f) {
        var edit = /\/profile$/.test(f.getAttribute("action"));
        return $$("textarea, input:not([type=hidden])", f).some(function (i) {
          if (i.type === "checkbox" || i.type === "radio") return edit && i.checked !== i.defaultChecked;
          return edit ? i.value !== i.defaultValue : i.value.trim() !== "";
        });
      });
    }

    // ---- the hint bar, as at the bottom of the terminal

    function hints() {
      var bar = document.getElementById("keys");
      if (!bar) return;
      var h;
      var act = document.activeElement;
      if (help) h = [["any key", "close"]];
      else if (line) h = line.ex
        ? [["enter", "run"], ["tab", "complete"], ["↑/↓", "choose"], ["esc", "cancel"]]
        : [["↑/↓", "choose"], ["enter", "run"], [":", "type a command"], ["esc", "cancel"]];
      else if (typing(act)) {
        h = act.id === "say-body" ? [["enter", "send"], ["@", "name someone"], ["esc", "leave input"]]
          : act.id === "q" ? [["enter", "filter"], ["esc", "done"]]
          : [[mod + "+enter", "save"], ["@", "name someone"], ["esc", "leave input"], [mod + "+k", "commands"]];
      } else if (region === "side") h = [["j/k", "move"], ["enter", "open"], ["space", "join/leave"], ["l", "posts"], ["?", "help"]];
      else switch (screen) {
        case "list": h = [["j/k", "move"], ["enter", "open"], ["n", "new post"], ["b", "all boards"], ["m", "mark read"], ["h", "your boards"], ["?", "help"]]; break;
        case "boards": h = [["j/k", "move"], ["space", "join or leave"], ["enter", "open board"], ["m", "mark read"], ["q", "back"]]; break;
        case "thread": h = [["j/k", "next reply"], ["r", "reply to this"], ["R", "reply to OP"], ["+", "helpful"], ["a", "accept answer"], ["h", "back"]]; break;
        case "chat": h = selecting()
          ? [["k/j", "grow/shrink"], ["t", "to post"], ["esc", "cancel"]]
          : [["enter", "type"], ["j/k", "rooms"], ["v", "select"], ["1 3", "tabs"], ["?", "help"]]; break;
        case "people": h = [["j/k", "move"], ["enter", "open"], ["/", "filter"], ["e", "edit my profile"], ["?", "help"]]; break;
        case "person": h = [["h", "back"], ["e", "edit my profile"], ["?", "help"]]; break;
        case "form": h = [[mod + "+enter", "save"], ["esc", "back"]]; break;
        default: h = [["1 2 3", "tabs"], ["?", "help"]];
      }
      // Every screen has the command line; say so where the help key is.
      if (!help && !line && !typing(act) && !selecting()) {
        var last = h[h.length - 1][0] === "?" ? h.pop() : null;
        h.push([":", "command"], [mod + "+k", "search commands"]);
        if (last) h.push(last);
      }
      bar.textContent = "";
      h.forEach(function (pair) {
        var k = document.createElement("b");
        k.textContent = pair[0];
        bar.appendChild(k);
        bar.appendChild(document.createTextNode(" " + pair[1]));
      });
    }

    // ---- ? is the same list the terminal shows

    var helpRows = [
      ["1 2 3", "switch between posts, chat and people"],
      ["j / k", "move down and up (arrow keys work too)"],
      ["enter", "open the selected board, post or person"],
      ["q or esc", "go back"],
      ["posts"],
      ["b", "list every board; space there joins or leaves one"],
      ["n", "start a post on this board"],
      ["r", "reply to the selected reply; R replies to the original post (OP)"],
      ["+", "mark the selected reply helpful"],
      ["h / l", "left and right: back out of a post or list, into one"],
      ["m", "mark every post on this board read; M does every board"],
      ["a", "accept the selected reply as the answer (your posts)"],
      [mod + "+enter", "post what you are writing (ctrl+s too); esc leaves the box"],
      ["chat"],
      ["enter", "send; esc leaves the input so the keys below work"],
      ["j / k", "switch rooms"],
      ["v then t", "select messages and turn them into a post"],
      ["people"],
      ["/", "filter by handle, name, or skill"],
      ["e", "edit your profile"],
      ["commands"],
      [mod + "+k", "search what this screen can do, and run it"],
      [":", "a command line, as in vim: it lists what fits as you type"],
      [":w  :q", "save what you are writing; go back (:q! leaves it unsaved)"],
      [":b name", "open a board; :bn and :bp are the next and the one before"],
      [":chat room", "open a chat room; :people rust filters people"],
      [":12  :$", "put the cursor on row 12; on the last row"]
    ];
    function showHelp() {
      help = document.createElement("div");
      help.className = "help-screen";
      help.setAttribute("role", "dialog");
      help.setAttribute("aria-label", "Keys");
      var h2 = document.createElement("h2");
      h2.textContent = "forge-bbs keys";
      var dl = document.createElement("dl");
      helpRows.forEach(function (r) {
        if (r.length === 1) {
          var head = document.createElement("div");
          head.className = "label"; head.textContent = r[0];
          dl.appendChild(head);
          return;
        }
        var dt = document.createElement("dt"); dt.textContent = r[0];
        var dd = document.createElement("dd"); dd.textContent = r[1];
        dl.appendChild(dt); dl.appendChild(dd);
      });
      help.appendChild(h2); help.appendChild(dl);
      help.addEventListener("click", hideHelp);
      document.body.appendChild(help);
      hints();
    }
    function hideHelp() { if (help) { help.remove(); help = null; hints(); } }

    // ---- the command line
    //
    // One box, two ways of using it. Opened with ":" it sits at the bottom
    // and takes a command by name, as vim does; what you typed is what
    // runs. Opened with ctrl+k it sits in the middle and searches the
    // commands by title; the highlighted one runs. Both offer only what
    // this screen can do.

    var line = null; // the open command line: { ex, box, input, list, from, cur, rows, sel }
    var boards = null; // every board's name, fetched the first time it is needed

    function learnBoards() {
      if (boards) return;
      boards = [];
      fetch("/boards", { credentials: "same-origin", headers: { "X-Requested-With": "fetch" } })
        .then(function (res) { return res.ok ? res.text() : ""; })
        .then(function (html) {
          var doc = new DOMParser().parseFromString(html, "text/html");
          boards = $$("#boards tbody th a", doc).map(function (a) { return a.textContent.trim(); });
          if (line) drawLine();
        })
        .catch(function () { boards = null; });
    }

    // nearest turns part of a name into the whole of it when only one fits.
    function nearest(arg, names) {
      var low = arg.toLowerCase();
      if (names.indexOf(low) !== -1) return low;
      var fits = names.filter(function (n) { return n.indexOf(low) === 0; });
      return fits.length === 1 ? fits[0] : arg;
    }

    // commands lists what can be done from here. ex is the names a command
    // answers to after ":". A command with off set is one this screen
    // cannot do: it is not offered, and asking for it by name says why.
    function commands(from, cur) {
      var out = [];
      function add(title, ex, key, run, more) {
        var c = { title: title, ex: ex.split(" "), key: key || "", run: run, arg: "", need: false, options: null, each: null, off: "" };
        Object.keys(more || {}).forEach(function (k) { c[k] = more[k]; });
        out.push(c);
      }
      function off(why) { return { off: why }; }
      var rooms = myRooms.map(function (r) { return r.replace(/^board:/, ""); });
      var names = boards || [];

      var form = saveForm(from);
      var button = form && $("button", form);
      var saveName = button ? button.textContent.trim() : "save";
      add(saveName.charAt(0).toUpperCase() + saveName.slice(1), "w write wq x", mod + "+enter",
        function () { submit(form); }, form ? null : off("nothing to save here"));
      add("Go back", "q quit back", "q", function (arg, bang) {
        if (!bang && unsaved()) { say("E37: No write since last change (add ! to override)"); return; }
        back();
      }, $("[data-back]") ? null : off("nothing to go back to: this is the top"));

      add("New post", "new n", "n", newPost,
        $('.actions a[href$="/new"]') ? null : off("a post starts on a board: open the board first"));
      switch (screen) {
        case "thread":
          add("Reply to the selected reply", "reply r", "r", function () { reply(cur); });
          add("Reply to the original post", "op R", "R", replyOP);
          add("Mark the selected reply helpful, or take it back", "helpful", "+", function () { helpful(cur); },
            cur && $('form[action$="/helpful"]', cur) ? null : off(MARK_OWN));
          add("Accept the selected reply as the answer, or take it back", "accept answer", "a", function () { accept(cur); },
            cur && $('form[action$="/answer"]', cur) ? null : off(NOT_YOURS));
          break;
        case "chat":
          add("Type a message", "i", "enter", type);
          add("Select messages to make a post from", "select", "v", select);
          add("Make a post from the selected messages", "post", "t", function () { submit($("#pick")); },
            picked().length ? null : off("select some messages first: v, or :select"));
          break;
      }

      // Joining and leaving: the board on screen, or the one under the cursor.
      var join = screen === "boards" ? cur && $('form[action$="/join"]', cur) : $('.actions form[action$="/join"]');
      if (join) {
        var slug = /\/b\/([^/]+)\/join$/.exec(join.getAttribute("action"))[1];
        var inIt = join.elements.joined.value === "0";
        add("Join " + slug, "join", screen === "boards" ? "space" : "", function () { submit(join); }, inIt ? off("you are already in " + slug) : null);
        add("Leave " + slug, "leave", screen === "boards" ? "space" : "", function () { submit(join); }, inIt ? null : off("you are not in " + slug));
      }
      var read = $('form[action="/read"]');
      if (read) {
        add(read.elements.scope.value === "all" ? "Mark every board read" : "Mark these posts read", "read", screen === "boards" ? "M" : "m", function (arg) {
          if (arg === "all") readAll(); else submit(read);
        }, { arg: "all", options: ["all"], each: read.elements.scope.value === "all" ? null : function () { return "Mark every board read"; } });
      }

      add("Posts: your feed", "posts feed", "1", function () { go("/"); });
      add("Notifications", "notifications notes", "", function () { go("/notifications"); });
      add("All boards", "boards", "b", function () { go("/boards"); });
      add("Open board", "b board", "", function (arg) { go("/b/" + encodeURIComponent(nearest(arg, names))); },
        { arg: "board", need: true, options: names, each: function (o) { return "Open board " + o; } });
      var rows = screen === "chat" ? $$(".rooms .side-row") : side ? $$(".side-row", side) : [];
      var here = rows.indexOf($(".side-row.here", screen === "chat" ? $(".rooms") : side));
      var what = screen === "chat" ? "room" : "board";
      if (rows.length) {
        add("Next " + what, "bn bnext", "", function () { go(rows[here + 1].href); }, here + 1 < rows.length ? null : off("that is the last " + what));
        add("Previous " + what, "bp bprevious bN", "", function () { go(rows[here - 1].href); }, here > 0 ? null : off("that is the first " + what));
      }
      add("Chat", "chat", "2", function (arg) { go(arg ? "/chat/" + encodeURIComponent(nearest(arg, rooms)) : "/chat"); },
        { arg: "room", options: rooms, each: function (o) { return "Chat in " + o; } });
      add("People", "people", "3", function (arg) { go(arg ? "/people?q=" + encodeURIComponent(arg) : "/people"); },
        { arg: "skill, name or handle" });
      add("Filter people", "filter", "/", function (arg) { go("/people?q=" + encodeURIComponent(arg)); },
        { arg: "skill, name or handle", need: true });
      add("Edit my profile", "profile e edit", "e", function () { go("/profile"); });
      var account = $(".foot a[href]");
      if (account) add("Account and sign out", "account", "", function () { go(account.href); });
      add("Show every key", "help h", "?", showHelp);
      return out;
    }

    // find is the command a typed name means. Only a whole name counts:
    // half of one is what tab is for, so :r never guesses at :read.
    function find(all, word) {
      return all.filter(function (c) { return c.ex.indexOf(word) !== -1; })[0] || null;
    }

    function run(c, arg, bang) {
      if (c.off) { say(c.off); return; }
      if (c.need && !arg) { say(":" + c.ex[0] + " needs a " + c.arg); return; }
      c.run(arg || "", !!bang);
    }

    // exec runs a line typed after ":".
    function exec(text, all) {
      text = text.trim();
      if (!text) return;
      if (/^(\d+|\$)$/.test(text)) {
        if (!items().length) { say("there are no rows to move through here"); return; }
        if (text === "$") move(0, "last"); else move(0, Math.max(parseInt(text, 10) - 1, 0));
        return;
      }
      var m = /^([A-Za-z]+)(!?)\s*(.*)$/.exec(text);
      var c = m && find(all, m[1]);
      if (!c) { say("E492: Not an editor command: " + text); return; }
      run(c, m[3], m[2]);
    }

    // score ranks a title against what was typed in the search: the words
    // in order beat the letters in order, and no match is -1.
    function score(text, q) {
      text = text.toLowerCase();
      if (!q) return 0;
      var at = text.indexOf(q);
      if (at === 0) return 0;
      if (at > 0) return text.charAt(at - 1) === " " ? 1 : 2;
      for (var i = 0, j = 0; i < text.length && j < q.length; i++) if (text.charAt(i) === q.charAt(j)) j++;
      return j === q.length ? 3 : -1;
    }

    // rows works out what to offer for what has been typed so far. Each
    // row has the text that would run it from ":".
    function lineRows() {
      var typed = line.input.value;
      var all = line.all;
      var rows = [];
      function row(c, title, text, arg, name) {
        rows.push({ c: c, title: title, text: text, key: arg === undefined ? c.key : "", arg: arg, name: name || c.ex[0] });
      }
      function called(c, o) { return c.each ? c.each(o) : c.title + " " + o; }
      var open = all.filter(function (c) { return !c.off; });
      if (line.ex) {
        var m = /^\s*([A-Za-z]*)(!?)(\s+)?(.*)$/.exec(typed);
        if (!m) return rows;
        if (m[3] === undefined) {
          if (m[4]) return rows; // a row number, or nothing that has a name
          open.forEach(function (c) {
            var name = c.ex.filter(function (n) { return n.indexOf(m[1]) === 0; })[0];
            if (name) row(c, c.title, name + (c.arg ? (c.need ? " <" + c.arg + ">" : " [" + c.arg + "]") : ""), undefined, name);
          });
          return rows;
        }
        var c = find(all, m[1]);
        if (c && !c.off && c.options) {
          c.options.forEach(function (o) {
            if (o.indexOf(m[4].toLowerCase()) === 0) row(c, called(c, o), m[1] + " " + o, o);
          });
        }
        return rows;
      }
      var q = typed.trim().toLowerCase();
      var scored = [];
      open.forEach(function (c) {
        var named = c.each && c.options ? c.options : [];
        if (!c.need || !named.length) scored.push([c, c.title, c.ex[0] + (c.need ? " <" + c.arg + ">" : ""), undefined]);
        named.forEach(function (o) { scored.push([c, called(c, o), c.ex[0] + " " + o, o]); });
      });
      scored.map(function (r, i) {
        var s = score(r[1], q);
        var byName = score(r[2], q);
        if (s < 0 || (byName >= 0 && byName + 1 < s)) s = byName < 0 ? -1 : byName + 1;
        return { r: r, s: s, i: i };
      }).filter(function (x) { return x.s >= 0; })
        .sort(function (a, b) { return a.s - b.s || a.i - b.i; })
        .forEach(function (x) { row.apply(null, x.r); });
      return rows;
    }

    function drawLine() {
      if (!line) return;
      line.all = commands(line.from, line.cur);
      line.rows = lineRows();
      line.sel = Math.min(line.sel, line.rows.length - 1);
      if (!line.ex && line.sel < 0 && line.rows.length) line.sel = 0;
      line.list.textContent = "";
      line.rows.forEach(function (r, i) {
        var li = document.createElement("li");
        li.id = "cmd-" + i;
        li.setAttribute("role", "option");
        li.setAttribute("aria-selected", i === line.sel ? "true" : "false");
        var t = document.createElement("span"); t.className = "cmd-t"; t.textContent = r.title;
        var x = document.createElement("span"); x.className = "cmd-x"; x.textContent = ":" + r.text;
        var k = document.createElement("b"); k.textContent = r.key;
        li.appendChild(t); li.appendChild(x); li.appendChild(k);
        li.addEventListener("mousedown", function (ev) { ev.preventDefault(); pickRow(r); });
        line.list.appendChild(li);
      });
      if (!line.rows.length && !line.ex) {
        var none = document.createElement("li");
        none.className = "cmd-none";
        none.textContent = "Nothing here is called that.";
        line.list.appendChild(none);
      }
      line.list.hidden = !line.list.firstChild;
      line.input.setAttribute("aria-expanded", line.rows.length ? "true" : "false");
      if (line.sel >= 0) {
        line.input.setAttribute("aria-activedescendant", "cmd-" + line.sel);
        line.list.children[line.sel].scrollIntoView({ block: "nearest" });
      } else line.input.removeAttribute("aria-activedescendant");
    }

    function openLine(ex, text) {
      var keep = line ? { from: line.from, cur: line.cur } : { from: document.activeElement, cur: current() };
      if (line) line.box.remove();
      learnBoards();
      var box = document.createElement("div");
      box.className = "cmd" + (ex ? " ex" : "");
      box.setAttribute("role", "dialog");
      box.setAttribute("aria-label", ex ? "Command line" : "Commands");
      var inner = document.createElement("div"); inner.className = "cmd-box";
      var top = document.createElement("div"); top.className = "cmd-line";
      var prompt = document.createElement("span"); prompt.className = "cmd-prompt"; prompt.textContent = ex ? ":" : "›";
      prompt.setAttribute("aria-hidden", "true");
      var input = document.createElement("input");
      input.id = "cmd-input";
      input.setAttribute("role", "combobox");
      input.setAttribute("aria-controls", "cmd-list");
      input.setAttribute("aria-label", ex ? "Command" : "Search commands");
      input.autocomplete = "off"; input.spellcheck = false;
      input.setAttribute("autocapitalize", "none");
      input.placeholder = ex ? "" : "What do you want to do?";
      input.value = text || "";
      var list = document.createElement("ul"); list.className = "cmd-list"; list.id = "cmd-list";
      list.setAttribute("role", "listbox");
      top.appendChild(prompt); top.appendChild(input);
      inner.appendChild(top); inner.appendChild(list);
      box.appendChild(inner);
      box.addEventListener("mousedown", function (ev) { if (ev.target === box) { ev.preventDefault(); closeLine(); } });
      document.body.appendChild(box);
      line = { ex: !!ex, box: box, input: input, list: list, from: keep.from, cur: keep.cur, rows: [], sel: ex ? -1 : 0, all: [] };
      input.addEventListener("input", function () {
        // ":" in an empty search is the way from one to the other.
        if (!line.ex && input.value === ":") { openLine(true); return; }
        line.sel = line.ex ? -1 : 0;
        drawLine();
      });
      input.focus();
      drawLine();
      hints();
    }

    function closeLine() {
      if (!line) return;
      var from = line.from;
      line.box.remove();
      line = null;
      if (from && from !== document.body && document.contains(from)) from.focus({ preventScroll: true });
      hints();
    }

    // pickRow runs a row. One that needs a name it does not have yet is
    // put on the command line for the name to be typed.
    function pickRow(r) {
      if (r.c.need && r.arg === undefined) { openLine(true, r.c.ex[0] + " "); return; }
      closeLine();
      run(r.c, r.arg);
    }

    function lineKey(ev) {
      var k = ev.key;
      if (document.activeElement !== line.input) line.input.focus();
      if (ev.ctrlKey || ev.metaKey || ev.altKey) return;
      var n = line.rows.length;
      var done = true;
      switch (k) {
        case "Escape": closeLine(); break;
        case "ArrowDown": if (n) line.sel = (line.sel + 1) % n; drawLine(); break;
        case "ArrowUp": if (n) line.sel = (line.sel + n - (line.sel < 0 ? 0 : 1)) % n; drawLine(); break;
        case "Tab":
          if (!line.ex) { if (n) line.sel = (line.sel + (ev.shiftKey ? n - 1 : 1)) % n; drawLine(); break; }
          var pick = line.rows[Math.max(line.sel, 0)];
          if (pick) {
            line.input.value = pick.arg !== undefined ? pick.text : pick.name + (pick.c.arg ? " " : "");
            line.sel = -1;
            drawLine();
          }
          break;
        case "Backspace":
          // As in vim: backspace on an empty line puts it away.
          if (line.ex && !line.input.value) closeLine(); else done = false;
          break;
        case "Enter":
          var row = line.rows[line.sel];
          if (row) { pickRow(row); break; }
          var text = line.input.value, all = line.all;
          closeLine();
          exec(text, all);
          break;
        default: done = false;
      }
      if (done) ev.preventDefault();
    }

    // ---- keys while a text box has the keyboard

    function whileTyping(ev, el) {
      if (ev.key === "s" && (ev.ctrlKey || ev.metaKey) && !ev.altKey && el.form && el.form.classList.contains("compose")) {
        ev.preventDefault();
        submit(el.form);
        return;
      }
      if (ev.key === "Escape") {
        ev.preventDefault();
        el.blur();
        hints();
      }
    }

    // ---- keys everywhere else

    function onKey(ev) {
      if (ev.defaultPrevented) return; // the @ list took it
      if (help) { ev.preventDefault(); hideHelp(); return; }
      var el = document.activeElement;
      var k = ev.key;
      var held = (ev.ctrlKey || ev.metaKey) && !ev.altKey;
      // ctrl+k in a text box on a Mac deletes to the end of the line, and
      // stays that way: there the palette is cmd+k.
      if (held && !ev.shiftKey && (k === "k" || k === "K") && !(mac && ev.ctrlKey && typing(el) && !line)) {
        ev.preventDefault();
        if (line && !line.ex) closeLine(); else openLine(false);
        return;
      }
      if (line) { lineKey(ev); return; }
      if (held && k === "Enter") {
        var form = saveForm(el);
        if (form) { ev.preventDefault(); submit(form); }
        return;
      }
      if (typing(el)) { whileTyping(ev, el); return; }
      if (ev.ctrlKey || ev.metaKey || ev.altKey) return; // the browser's own
      if (k === ":") { ev.preventDefault(); openLine(true); return; }
      // Someone tabbing through the page means the link or button they are
      // on, not the cursor's row.
      if ((k === "Enter" || k === " ") && el && /^(A|BUTTON|SUMMARY)$/.test(el.tagName)) return;
      var cur = current();
      var done = true;

      if (selecting()) {
        switch (k) {
          case "k": case "ArrowUp": grow(-1); break;
          case "j": case "ArrowDown": grow(1); break;
          case "t": submit($("#pick")); break;
          case "Escape": case "v": case "q": unpick(); break;
          default: done = false;
        }
        if (done) { ev.preventDefault(); hints(); }
        return;
      }

      switch (k) {
        case "?": showHelp(); break;
        case "1": go("/"); break;
        case "2": go("/chat"); break;
        case "3": go("/people"); break;
        default: done = false;
      }
      if (!done && region === "side") {
        done = true;
        switch (k) {
          case "j": case "ArrowDown": move(1); break;
          case "k": case "ArrowUp": move(-1); break;
          case "Enter": open(); break;
          case "l": case "ArrowRight":
            if (cur && cur.classList.contains("here")) { region = "main"; redraw(); } else open();
            break;
          case " ":
            var slug = cur && /^\/b\/([^/]+)$/.exec(cur.getAttribute("href"));
            if (slug) send("/b/" + slug[1] + "/join", { joined: cur.classList.contains("guest") ? "1" : "0", "return": location.pathname });
            break;
          case "b": go("/boards"); break;
          default: done = false;
        }
      } else if (!done) {
        done = true;
        switch (screen + " " + k) {
          case "list j": case "list ArrowDown": case "boards j": case "boards ArrowDown":
          case "thread j": case "thread ArrowDown": case "people j": case "people ArrowDown": move(1); break;
          case "list k": case "list ArrowUp": case "boards k": case "boards ArrowUp":
          case "thread k": case "thread ArrowUp": case "people k": case "people ArrowUp": move(-1); break;
          case "list g": case "boards g": case "thread g": case "people g":
          case "list Home": case "boards Home": case "thread Home": move(0, "first"); break;
          case "list G": case "boards G": case "thread G": case "people G":
          case "list End": case "boards End": case "thread End": move(0, "last"); break;

          case "list Enter": case "list l": case "list ArrowRight":
          case "boards Enter": case "boards l": case "boards ArrowRight":
          case "people Enter": case "people l": case "people ArrowRight": open(); break;

          case "list h": case "list ArrowLeft": case "list Escape":
            if (side) { region = "side"; redraw(); }
            break;
          case "list b": go("/boards"); break;
          case "list n": newPost(); break;
          case "list m": submit($('.head form[action="/read"]')); break;
          case "list M": case "boards M": readAll(); break;

          case "boards  ": case "boards x": submit(cur && $("form", cur)); break;
          case "boards m":
            var b = cur && /^\/b\/([^/]+)$/.exec(link(cur).getAttribute("href"));
            if (b) send("/read", { scope: "board", board: b[1], "return": "/boards" });
            break;
          case "boards q": case "boards Escape": case "boards b": case "boards h":
          case "boards ArrowLeft": case "boards Backspace": back(); break;

          case "thread r": reply(cur); break;
          case "thread R": replyOP(); break;
          case "thread +": case "thread =": helpful(cur); break;
          case "thread a": accept(cur); break;
          case "thread q": case "thread Escape": case "thread h":
          case "thread ArrowLeft": case "thread Backspace": back(); break;

          case "chat Enter": case "chat i": type(); break;
          case "chat j": case "chat ArrowDown": room(1); break;
          case "chat k": case "chat ArrowUp": room(-1); break;
          case "chat v": select(); break;

          case "people /":
            var q = $("#q");
            if (q) { q.focus(); q.select(); }
            break;
          case "people e": case "person e": go("/profile"); break;
          case "people Escape":
            if (location.search) go("/people");
            break;
          case "person q": case "person Escape": case "person h":
          case "person ArrowLeft": case "person Backspace":
          case "form q": case "form Escape": case "form h": case "form Backspace": back(); break;

          default: done = false;
        }
      }
      if (done) { ev.preventDefault(); hints(); }
    }

    document.addEventListener("keydown", onKey);
    document.addEventListener("focusin", hints);
    document.addEventListener("focusout", function () { setTimeout(hints, 0); });
    document.addEventListener("change", hints);
    redraw();
    return { redraw: redraw };
  })();
})();
