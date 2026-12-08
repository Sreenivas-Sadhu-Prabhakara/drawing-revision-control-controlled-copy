/* Drawing Revision Control — the local interface.
 *
 * Every rule lives in the Go package behind /api. This file reads the answers
 * and draws them; it decides nothing for itself, so there is no second copy of
 * the supersede or recall rules to drift from the one that is tested.
 *
 * Everything is built with createElement and textContent, never innerHTML: a
 * drawing title or a change note is whatever somebody typed. */
(function () {
  "use strict";

  /* ---------- helpers ---------- */

  function byId(id) { return document.getElementById(id); }

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
  }

  function clear(node) { while (node.firstChild) node.removeChild(node.firstChild); }

  function td(row, text, className) { var c = el("td", className, text); row.appendChild(c); return c; }

  function button(label, onClick, className) {
    var b = el("button", className || "", label);
    b.type = "button";
    b.addEventListener("click", onClick);
    return b;
  }

  function flash(message, level, list) {
    var box = byId("flash");
    clear(box);
    box.appendChild(document.createTextNode(message || ""));
    if (list && list.length) {
      var ul = el("ul");
      list.forEach(function (item) { ul.appendChild(el("li", "", item)); });
      box.appendChild(ul);
    }
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
  }

  function fail(err) { flash(err && err.message ? err.message : String(err), "bad"); }

  function api(method, path, body) {
    var options = { method: method, headers: {} };
    if (body instanceof FormData) {
      options.body = body;
    } else if (body !== undefined) {
      options.headers["Content-Type"] = "application/json";
      options.body = JSON.stringify(body);
    }
    return fetch(path, options).then(function (response) {
      return response.json().then(function (payload) {
        if (!response.ok) throw new Error((payload && payload.error) || ("the tool returned " + response.status));
        return payload;
      });
    });
  }

  function qs(params) {
    return Object.keys(params).map(function (k) {
      return encodeURIComponent(k) + "=" + encodeURIComponent(params[k] == null ? "" : params[k]);
    }).join("&");
  }

  function copyLabel(no) { var s = String(no); while (s.length < 4) s = "0" + s; return "CC-" + s; }

  var STATUS_CHIP = { active: "green", pending: "amber", obsolete: "red", issued: "", returned: "green", destroyed: "green", open: "", closed: "green" };
  function chip(status) { return el("span", "chip " + (STATUS_CHIP[status] || ""), status || "—"); }

  /* ---------- who and when ---------- */

  var actorInput = byId("actor");
  var onInput = byId("on");
  try { actorInput.value = localStorage.getItem("drc-actor") || ""; } catch (e) { /* private mode */ }
  actorInput.addEventListener("change", function () {
    try { localStorage.setItem("drc-actor", actorInput.value.trim()); } catch (e) { /* private mode */ }
  });

  function signed(body) {
    body.by = actorInput.value.trim();
    body.on = onInput.value || "";
    return body;
  }

  /* ---------- state ---------- */

  var state = null;
  var selected = 0; // drawing open in the detail view

  function drawing(id) {
    for (var i = 0; i < state.drawings.length; i++) if (state.drawings[i].id === id) return state.drawings[i];
    return null;
  }
  function active(d) {
    for (var i = 0; i < d.revisions.length; i++) if (d.revisions[i].status === "active") return d.revisions[i];
    return null;
  }
  function revStatus(d, rev) {
    if (!d) return "";
    for (var i = 0; i < d.revisions.length; i++) if (d.revisions[i].rev.toLowerCase() === String(rev).toLowerCase()) return d.revisions[i].status;
    return "";
  }
  function name(d) { return d ? d.customer + " · " + d.number : "?"; }

  function load() {
    var asOf = onInput.value ? "?" + qs({ asOf: onInput.value }) : "";
    return api("GET", "/api/state" + asOf).then(function (s) {
      state = s;
      if (!onInput.value) onInput.value = s.today;
      byId("data-file").textContent = s.dataFile;
      byId("data-file-full").textContent = "Register: " + s.dataFile + "\nDrawing files: " + s.filesDir;
      byId("s-shop").value = s.shop || "";
      drawAll();
    }).catch(fail);
  }

  /* run a write, reload, and say what happened */
  function act(method, path, body, done) {
    return api(method, path, body).then(function (out) {
      return load().then(function () { if (done) done(out); });
    }).catch(fail);
  }

  function drawAll() {
    drawExposure();
    drawDrawings();
    drawDetail();
    drawCopies();
    drawJobs();
    drawHistory();
    fillSelects();
  }

  /* ---------- tabs ---------- */

  var tabs = Array.prototype.slice.call(document.querySelectorAll("[data-tab]"));
  function show(tab) {
    tabs.forEach(function (b) {
      var on = b.getAttribute("data-tab") === tab;
      b.setAttribute("aria-pressed", on ? "true" : "false");
      byId("panel-" + b.getAttribute("data-tab")).hidden = !on;
    });
    flash("");
  }
  tabs.forEach(function (b) { b.addEventListener("click", function () { show(b.getAttribute("data-tab")); }); });

  onInput.addEventListener("change", load);

  /* ---------- exposure ---------- */

  function drawExposure() {
    var s = state.summary;
    var counts = byId("counts");
    clear(counts);
    [["Stop now", s.stop, s.stop ? "red" : "green"], ["Act soon", s.act, s.act ? "amber" : "green"], ["Record gaps", s.watch, ""],
      ["Copies out", s.copiesOut, ""], ["Open jobs", s.openJobs, ""], ["Drawings", s.drawings, ""]].forEach(function (c) {
      var box = el("div", "c " + c[2]);
      box.appendChild(el("div", "n", c[1]));
      box.appendChild(el("div", "l", c[0]));
      counts.appendChild(box);
    });

    var list = byId("findings");
    clear(list);
    if (!state.findings.length) {
      list.appendChild(el("p", "empty", state.drawings.length
        ? "Nothing on the floor is bound to an obsolete revision, and nothing is waiting for review."
        : "The register is empty. Start under Drawings & revisions."));
      return;
    }
    var LABEL = { "job-on-obsolete": "Job on an obsolete revision", "copy-obsolete": "Obsolete copy still on the floor",
      "pending-review": "New revision awaiting review", "no-file": "Released with no drawing file" };
    state.findings.forEach(function (f) {
      var box = el("div", "finding " + f.severity);
      var head = el("div", "head");
      head.appendChild(el("span", "chip " + (f.severity === "stop" ? "red" : f.severity === "act" ? "amber" : ""), f.severity));
      head.appendChild(el("span", "name", LABEL[f.kind] || f.kind));
      head.appendChild(el("span", "", f.customer + " · " + f.number + " rev " + f.rev));
      if (f.since) head.appendChild(el("span", "days", f.days + " day" + (f.days === 1 ? "" : "s") + " since " + f.since));
      box.appendChild(head);
      box.appendChild(el("p", "", f.message));
      var row = el("div", "btnrow");
      if (f.kind === "copy-obsolete") {
        row.appendChild(button("Mark " + copyLabel(f.copyNo) + " returned", function () { closeCopy(f.copyNo, "returned"); }, "btn ghost"));
        row.appendChild(button("Mark destroyed", function () { closeCopy(f.copyNo, "destroyed"); }, "btn ghost"));
      } else if (f.kind === "job-on-obsolete" && f.current) {
        row.appendChild(button("Rebind " + f.job + " to rev " + f.current, function () { rebind(f.job); }, "btn ghost"));
      } else if (f.kind === "pending-review" || f.kind === "no-file") {
        row.appendChild(button("Open the drawing", function () { openDrawing(f.drawingId); }, "btn ghost"));
      }
      if (row.firstChild) box.appendChild(row);
      list.appendChild(box);
    });
  }

  /* ---------- check ---------- */

  function showVerdict(v) {
    var out = byId("check-answer");
    clear(out);
    var box = el("div", "verdict " + (v.proceed ? "yes" : "no"));
    box.appendChild(el("div", "k", v.copy ? copyLabel(v.copy.no) + " · issued to " + v.copy.issuedTo + " on " + v.copy.issuedOn : "Revision " + v.asked));
    box.appendChild(el("div", "v", v.proceed ? "Current — go ahead" : ({ superseded: "Obsolete — stop", pending: "Not released — stop", ambiguous: "Which customer?" }[v.verdict] || "Not on the register — stop")));
    box.appendChild(el("div", "sub", v.message));
    out.appendChild(box);
  }

  byId("check-form").addEventListener("submit", function (e) {
    e.preventDefault();
    api("GET", "/api/verify?" + qs({ customer: byId("check-customer").value, number: byId("check-number").value, rev: byId("check-rev").value }))
      .then(showVerdict).catch(fail);
  });
  byId("check-copy-form").addEventListener("submit", function (e) {
    e.preventDefault();
    api("GET", "/api/verify?" + qs({ copy: byId("check-copy").value })).then(showVerdict).catch(fail);
  });

  /* ---------- drawings ---------- */

  function countFor(list, id, status) {
    return list.filter(function (x) { return x.drawingId === id && x.status === status; }).length;
  }

  function drawDrawings() {
    var body = byId("drawings-table").tBodies[0];
    clear(body);
    if (!state.drawings.length) {
      var r = el("tr"); td(r, "No drawings yet. Add the first one below.", "empty").colSpan = 8; body.appendChild(r);
    }
    state.drawings.forEach(function (d) {
      var row = el("tr", d.id === selected ? "sel" : "");
      var a = active(d);
      td(row, d.customer);
      td(row, d.number, "mono");
      var t = td(row, d.title || "—");
      if (d.partNumber) t.appendChild(el("span", "sub2", "part " + d.partNumber));
      td(row, a ? "rev " + a.rev : "none released");
      var pending = d.revisions.filter(function (rv) { return rv.status === "pending"; }).map(function (rv) { return rv.rev; });
      td(row, pending.join(", ") || "—");
      td(row, countFor(state.copies, d.id, "issued"), "num");
      td(row, countFor(state.jobs, d.id, "open"), "num");
      td(row, "", "acts").appendChild(button("Open", function () { openDrawing(d.id); }));
      body.appendChild(row);
    });
    var list = byId("customers");
    clear(list);
    uniqueCustomers().forEach(function (c) { var o = el("option"); o.value = c; list.appendChild(o); });
  }

  function uniqueCustomers() {
    var seen = {};
    return state.drawings.map(function (d) { return d.customer; }).filter(function (c) {
      var k = c.toLowerCase(); if (seen[k]) return false; seen[k] = true; return true;
    }).sort();
  }

  function openDrawing(id) {
    selected = id;
    show("drawings");
    drawDrawings();
    drawDetail();
    byId("detail").scrollIntoView({ block: "start" });
  }

  function drawDetail() {
    var d = selected && drawing(selected);
    byId("detail").hidden = !d;
    if (!d) return;
    byId("detail-head").textContent = name(d) + (d.title ? " — " + d.title : "");
    var a = active(d);
    byId("detail-meta").textContent = (a ? "Current revision " + a.rev + ", released " + a.releasedOn + " by " + a.approvedBy + "." : "No revision released.") +
      (d.partNumber ? " Part " + d.partNumber + "." : "");
    byId("e-title").value = d.title || "";
    byId("e-part").value = d.partNumber || "";

    var body = byId("revisions-table").tBodies[0];
    clear(body);
    if (!d.revisions.length) {
      var r = el("tr"); td(r, "No revisions yet. Record the one you have below.", "empty").colSpan = 7; body.appendChild(r);
    }
    d.revisions.slice().reverse().forEach(function (rv) {
      var row = el("tr", rv.status === "obsolete" ? "gone" : "");
      td(row, rv.rev, "mono");
      td(row, "").appendChild(chip(rv.status));
      var rec = td(row, rv.receivedOn);
      if (rv.receivedVia) rec.appendChild(el("span", "sub2", rv.receivedVia));
      td(row, rv.change || "—");
      var fileCell = td(row, "");
      if (rv.file) {
        var link = el("a", "", rv.file.name);
        link.href = "/api/file?" + qs({ sha: rv.file.sha256 });
        fileCell.appendChild(link);
        fileCell.appendChild(el("span", "sub2 mono", "sha256 " + rv.file.sha256.slice(0, 12) + "… · " + Math.ceil(rv.file.size / 1024) + " KB"));
      } else if (rv.status !== "pending") {
        fileCell.appendChild(el("span", "sub2", "none"));
      }
      if (rv.status === "pending") {
        var input = el("input");
        input.type = "file";
        input.setAttribute("aria-label", "Upload the drawing file for revision " + rv.rev);
        input.addEventListener("change", function () { if (input.files[0]) uploadFile(d, rv, input.files[0]); });
        fileCell.appendChild(input);
      }
      var when = td(row, "");
      if (rv.releasedOn) when.appendChild(el("span", "", "released " + rv.releasedOn + " · " + rv.approvedBy));
      if (rv.obsoletedOn) when.appendChild(el("span", "sub2", "obsolete " + rv.obsoletedOn + " · " + rv.obsoleteReason));
      var acts = td(row, "", "acts");
      if (rv.status === "pending") acts.appendChild(button("Review & release", function () { release(d, rv); }));
      body.appendChild(row);
    });
  }

  function uploadFile(d, rv, file) {
    var form = new FormData();
    form.append("file", file);
    var s = signed({});
    act("POST", "/api/revision/file?" + qs({ drawingId: d.id, rev: rv.rev, by: s.by, on: s.on }), form, function (ref) {
      flash("Attached " + ref.name + " to " + d.number + " rev " + rv.rev + ".", "ok");
    });
  }

  function release(d, rv) {
    var by = actorInput.value.trim();
    if (!by) { flash("Put your name in first: the person releasing a revision is recorded as its approver.", "bad"); actorInput.focus(); return; }
    var older = d.revisions.filter(function (x) { return x.seq < rv.seq && x.status !== "obsolete"; }).map(function (x) { return x.rev; });
    var msg = "Release " + d.number + " rev " + rv.rev + ", approved by " + by + "?" +
      (older.length ? "\n\nRevision " + older.join(", ") + " will become OBSOLETE." : "") +
      (rv.file ? "" : "\n\nNo drawing file is attached; once released, none can be.");
    if (!window.confirm(msg)) return;
    act("POST", "/api/release", signed({ drawingId: d.id, rev: rv.rev }), function (ch) {
      var todo = [];
      ch.recall.forEach(function (c) { todo.push("Recall " + copyLabel(c.no) + " (rev " + c.rev + ") from " + c.issuedTo); });
      ch.rebind.forEach(function (j) { todo.push("Job " + j.number + " is still bound to rev " + j.rev + ": rebind it or confirm with the customer"); });
      flash("Released rev " + ch.released + "." + (ch.superseded.length ? " Obsolete now: " + ch.superseded.join(", ") + "." : "") +
        (todo.length ? " Do this now:" : ""), todo.length ? "bad" : "ok", todo);
    });
  }

  byId("drawing-form").addEventListener("submit", function (e) {
    e.preventDefault();
    act("POST", "/api/drawing", signed({ customer: byId("d-customer").value, number: byId("d-number").value, title: byId("d-title").value, partNumber: byId("d-part").value }), function (d) {
      e.target.reset();
      openDrawing(d.id);
      flash("Added " + d.customer + " " + d.number + ". Record the revision you have.", "ok");
    });
  });

  byId("revision-form").addEventListener("submit", function (e) {
    e.preventDefault();
    act("POST", "/api/revision", signed({ drawingId: selected, rev: byId("r-rev").value, receivedOn: byId("r-received").value, receivedVia: byId("r-via").value, change: byId("r-change").value }), function (rv) {
      e.target.reset();
      flash("Rev " + rv.rev + " recorded as pending. Attach the file, then review and release it.", "ok");
    });
  });

  byId("edit-form").addEventListener("submit", function (e) {
    e.preventDefault();
    act("PUT", "/api/drawing", signed({ drawingId: selected, title: byId("e-title").value, partNumber: byId("e-part").value }), function () { flash("Saved.", "ok"); });
  });

  byId("withdraw-form").addEventListener("submit", function (e) {
    e.preventDefault();
    var d = drawing(selected);
    if (!window.confirm("Withdraw " + name(d) + "? Every revision becomes obsolete and nothing replaces it.")) return;
    act("POST", "/api/withdraw", signed({ drawingId: selected, reason: byId("w-reason").value }), function (ch) {
      e.target.reset();
      flash("Withdrawn. Obsolete now: " + ch.superseded.join(", ") + "." + (ch.recall.length + ch.rebind.length ? " Copies to recall: " + ch.recall.length + ", jobs to resolve: " + ch.rebind.length + "." : ""), "ok");
    });
  });

  /* ---------- copies ---------- */

  function drawCopies() {
    var onlyOut = byId("only-out").checked;
    var body = byId("copies-table").tBodies[0];
    clear(body);
    var rows = state.copies.filter(function (c) { return !onlyOut || c.status === "issued"; }).slice().reverse();
    if (!rows.length) { var r = el("tr"); td(r, onlyOut ? "No controlled copies are out." : "No copies issued yet.", "empty").colSpan = 8; body.appendChild(r); }
    rows.forEach(function (c) {
      var d = drawing(c.drawingId);
      var now = revStatus(d, c.rev);
      var row = el("tr", c.status === "issued" && now === "obsolete" ? "gone" : "");
      td(row, copyLabel(c.no), "mono");
      td(row, name(d));
      td(row, c.rev, "mono");
      td(row, "").appendChild(chip(now));
      td(row, c.issuedTo);
      var iss = td(row, c.issuedOn); iss.appendChild(el("span", "sub2", c.issuedBy));
      var st = td(row, ""); st.appendChild(chip(c.status));
      if (c.closedOn) st.appendChild(el("span", "sub2", c.closedOn + " · " + c.closedBy));
      var acts = td(row, "", "acts");
      if (c.status === "issued") {
        acts.appendChild(button("Returned", function () { closeCopy(c.no, "returned"); }));
        acts.appendChild(button("Destroyed", function () { closeCopy(c.no, "destroyed"); }, "danger"));
        acts.appendChild(button("Stamp", function () { showStamp(c); }));
      }
      body.appendChild(row);
    });
  }
  byId("only-out").addEventListener("change", drawCopies);

  function closeCopy(no, status) {
    act("POST", "/api/copy/close", signed({ no: no, status: status }), function () { flash(copyLabel(no) + " marked " + status + ".", "ok"); });
  }

  function showStamp(c) {
    var d = drawing(c.drawingId);
    var box = byId("stamp");
    clear(box);
    box.appendChild(el("div", "t", "CONTROLLED COPY"));
    box.appendChild(el("div", "no", copyLabel(c.no)));
    var dl = el("dl");
    [["Shop", state.shop || "—"], ["Customer", d.customer], ["Drawing", d.number + (d.title ? " — " + d.title : "")], ["Revision", c.rev],
      ["Issued to", c.issuedTo], ["Issued", c.issuedOn + " by " + c.issuedBy]].forEach(function (p) {
      dl.appendChild(el("dt", "", p[0])); dl.appendChild(el("dd", "", p[1]));
    });
    box.appendChild(dl);
    box.appendChild(el("p", "warn", "Check the copy number against the register before use. Return this copy when the revision changes."));
    byId("stamp-wrap").hidden = false;
  }
  byId("stamp-print").addEventListener("click", function () {
    document.body.classList.add("print-stamp");
    window.print();
    document.body.classList.remove("print-stamp");
  });

  byId("copy-form").addEventListener("submit", function (e) {
    e.preventDefault();
    act("POST", "/api/copy", signed({ drawingId: Number(byId("c-drawing").value), issuedTo: byId("c-to").value }), function (c) {
      byId("c-to").value = "";
      showStamp(c);
      flash("Issued " + copyLabel(c.no) + " of rev " + c.rev + " to " + c.issuedTo + ". Print the stamp and fix it to the copy.", "ok");
    });
  });

  /* ---------- jobs ---------- */

  function drawJobs() {
    var onlyOpen = byId("only-open").checked;
    var body = byId("jobs-table").tBodies[0];
    clear(body);
    var rows = state.jobs.filter(function (j) { return !onlyOpen || j.status === "open"; }).slice().reverse();
    if (!rows.length) { var r = el("tr"); td(r, onlyOpen ? "No open jobs." : "No jobs yet.", "empty").colSpan = 8; body.appendChild(r); }
    rows.forEach(function (j) {
      var d = drawing(j.drawingId);
      var now = revStatus(d, j.rev);
      var a = d && active(d);
      var row = el("tr", j.status === "open" && now === "obsolete" ? "gone" : "");
      td(row, j.number, "mono");
      td(row, name(d));
      td(row, j.rev, "mono");
      td(row, "").appendChild(chip(now));
      td(row, j.qty, "num");
      td(row, j.openedOn);
      var st = td(row, ""); st.appendChild(chip(j.status));
      if (j.closedOn) st.appendChild(el("span", "sub2", j.closedOn));
      var acts = td(row, "", "acts");
      if (j.status === "open") {
        if (a && a.rev !== j.rev) acts.appendChild(button("Rebind to " + a.rev, function () { rebind(j.number); }));
        acts.appendChild(button("Close", function () {
          act("POST", "/api/job/close", signed({ job: j.number }), function () { flash("Job " + j.number + " closed.", "ok"); });
        }));
      }
      body.appendChild(row);
    });
  }
  byId("only-open").addEventListener("change", drawJobs);

  function rebind(job) {
    act("POST", "/api/job/rebind", signed({ job: job }), function (res) {
      flash("Job " + res.job.number + " is now bound to rev " + res.job.rev + ".", res.warnings.length ? "bad" : "ok", res.warnings);
    });
  }

  byId("job-form").addEventListener("submit", function (e) {
    e.preventDefault();
    act("POST", "/api/job", signed({ job: byId("j-number").value, drawingId: Number(byId("j-drawing").value), qty: parseInt(byId("j-qty").value, 10) || 0 }), function (res) {
      e.target.reset();
      flash("Job " + res.job.number + " bound to rev " + res.job.rev + ".", res.warnings.length ? "bad" : "ok", res.warnings);
    });
  });

  /* ---------- history ---------- */

  function drawHistory() {
    var body = byId("history-table").tBodies[0];
    clear(body);
    state.events.slice().reverse().forEach(function (ev) {
      var row = el("tr");
      td(row, ev.on);
      td(row, ev.kind, "mono");
      td(row, ev.actor);
      td(row, ev.drawingId ? name(drawing(ev.drawingId)) : "");
      td(row, ev.rev || "", "mono");
      td(row, ev.copyNo ? copyLabel(ev.copyNo) : (ev.job || ""), "mono");
      td(row, ev.detail || "");
      body.appendChild(row);
    });
  }

  byId("settings-form").addEventListener("submit", function (e) {
    e.preventDefault();
    act("PUT", "/api/settings", { shop: byId("s-shop").value }, function () { flash("Saved.", "ok"); });
  });

  /* ---------- selects ---------- */

  function fillSelects() {
    var released = state.drawings.filter(function (d) { return active(d); });
    [byId("c-drawing"), byId("j-drawing")].forEach(function (sel) {
      var keep = sel.value;
      clear(sel);
      if (!released.length) { var o = el("option", "", "No released drawings yet"); o.value = ""; sel.appendChild(o); }
      released.forEach(function (d) {
        var opt = el("option", "", name(d) + " — rev " + active(d).rev);
        opt.value = String(d.id);
        sel.appendChild(opt);
      });
      if (keep) sel.value = keep;
    });
    var cs = byId("check-customer");
    var keepC = cs.value;
    clear(cs);
    var any = el("option", "", "Any customer"); any.value = ""; cs.appendChild(any);
    uniqueCustomers().forEach(function (c) { var o = el("option", "", c); o.value = c; cs.appendChild(o); });
    cs.value = keepC;
  }

  load();
})();
