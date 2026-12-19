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
      i = to === "first" ? 0 : to === "last" ? all.length - 1 : Math.min(Math.max(i + d, 0), all.length - 1);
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

    // ---- the hint bar, as at the bottom of the terminal

    function hints() {
      var bar = document.getElementById("keys");
      if (!bar) return;
      var h;
      var act = document.activeElement;
      if (help) h = [["any key", "close"]];
      else if (typing(act)) {
        h = act.id === "say-body" ? [["enter", "send"], ["@", "name someone"], ["esc", "leave input"]]
          : act.id === "q" ? [["enter", "filter"], ["esc", "done"]]
          : [["ctrl+s", "save"], ["@", "name someone"], ["esc", "leave input"]];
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
        case "form": h = [["ctrl+s", "save"], ["esc", "back"]]; break;
        default: h = [["1 2 3", "tabs"], ["?", "help"]];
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
      ["ctrl+s", "post what you are writing; esc leaves the box"],
      ["chat"],
      ["enter", "send; esc leaves the input so the keys below work"],
      ["j / k", "switch rooms"],
      ["v then t", "select messages and turn them into a post"],
      ["people"],
      ["/", "filter by handle, name, or skill"],
      ["e", "edit your profile"]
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
      if (typing(el)) { whileTyping(ev, el); return; }
      if (ev.ctrlKey || ev.metaKey || ev.altKey) return; // the browser's own
      var k = ev.key;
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
          case "list n":
            var fresh = $('.actions a[href$="/new"]');
            if (fresh) go(fresh.href); else say("a post starts on a board: pick one on the left, then n");
            break;
          case "list m": submit($('.head form[action="/read"]')); break;
          case "list M": case "boards M": send("/read", { scope: "all", "return": location.pathname }); break;

          case "boards  ": case "boards x": submit(cur && $("form", cur)); break;
          case "boards m":
            var b = cur && /^\/b\/([^/]+)$/.exec(link(cur).getAttribute("href"));
            if (b) send("/read", { scope: "board", board: b[1], "return": "/boards" });
            break;
          case "boards q": case "boards Escape": case "boards b": case "boards h":
          case "boards ArrowLeft": case "boards Backspace": back(); break;

          case "thread r":
            var reply = cur && $("a[data-reply]", cur);
            if (reply) reply.click();
            break;
          case "thread R":
            var first = $("#posts a[data-reply]");
            if (first) first.click();
            break;
          case "thread +": case "thread =":
            if (!submit(cur && $('form[action$="/helpful"]', cur))) say("you cannot mark your own post helpful");
            break;
          case "thread a":
            if (!submit(cur && $('form[action$="/answer"]', cur))) say("only the person who wrote the post can accept an answer, and not the opening post");
            break;
          case "thread q": case "thread Escape": case "thread h":
          case "thread ArrowLeft": case "thread Backspace": back(); break;

          case "chat Enter": case "chat i":
            var box = $("#say-body");
            if (box) box.focus();
            break;
          case "chat j": case "chat ArrowDown": room(1); break;
          case "chat k": case "chat ArrowUp": room(-1); break;
          case "chat v":
            var all = boxes();
            if (!all.length) { say("nothing to select yet"); break; }
            all[all.length - 1].checked = true;
            $("#msgs").classList.add("selecting");
            break;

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
