// Settings › Sync's form: the official 坚果云 WebDAV server, Export and
// Import, what putting a file's sign-ins in came to (qianxunji,
// curtinp118 on Discord), and the asks before a Restore or an Upload
// (#847, #5720), and the lines under Sync's row about sign-ins
// (syncSignIns). app.js imports this when one of them opens (syncFile) or
// has a line to say, so it weighs nothing on the core.

// syncSignIns puts Sync's lines about sign-ins under its row (sub): the
// subscriptions the synced settings use that aren't signed in here, and
// the ones that stay signed in on another computer
window.syncSignIns = function (v, sub) {
  // subscriptions synced with no account here (悠悠哥 on Discord)
  // with sign-ins synced, it is one no other computer shared
  if (v.signIn?.length) sub.after(el("div", "sub wraps sync-sign-in",
    t("Your synced settings use {names}, which isn't signed in on this computer, and no other computer synced its sign-in. To use it here, sign in in Providers › Add a provider; if you don't, nothing needs doing.", { names: subNames(v.signIn) })));
  // sign-ins that work on one computer at a time stay where they are (#9861)
  if (v.signInsStay?.length) sub.after(el("div", "sub wraps sync-sign-in-stay", t("{names}: signed in on another computer and not synced, since each works on one computer at a time. To use it here, sign in in Providers › Add a provider.", { names: v.signInsStay.join(", ") })));
  // the ones another computer keeps on the server for itself (migken,
  // plugins#2476): taken here only when asked, and that computer lets go
  // of them at its next sync
  for (const p of [...(v.parked || [])].reverse()) {
    const line = el("div", "sub wraps sync-parked");
    const take = el("button", "text sync-parked-take", t("Take them here…"));
    take.type = "button";
    take.onclick = async () => {
      const ok = await confirmAction(t("Take the sign-ins from {computer}?", { computer: p.name }),
        t("{names} will be signed in here and taken off the server. {computer} lets go of them the next time it syncs; until then both use the same sign-in, and the vendor may sign one of them out. Take them only from a computer that's gone or no longer used.", { names: p.subs.join(", "), computer: p.name }),
        t("Take them here"));
      if (!ok) return;
      take.classList.add("busy");
      try { renderSync(await api("davsync/take-parked", { computer: p.computer })); } catch (e) {
        take.classList.remove("busy");
        line.classList.add("bad");
        line.replaceChildren(t(e.message));
      }
    };
    line.append(t("{names}: kept on the server for {computer}, updated {when}.", { names: p.subs.join(", "), computer: p.name, when: syncWhen(p.at) }), " ", take);
    sub.after(line);
  }
};

// syncBar ends a Sync form with its error line and its buttons, and gives
// back what says the error; autobackup.js's passphrase form uses it too
window.syncBar = function (ed, err, ...tools) {
  const bar = el("div", "bar");
  bar.append(...tools);
  const error = el("div", "editor-error", "");
  error.setAttribute("role", "alert");
  ed.append(error, bar);
  return (msg) => { ed.querySelector(".editor-error").textContent = msg || ""; };
};

// davForm: the kind picked shows one set of fields; drafts survive switching.
// Inactive servers keep their settings for moving sync back.
window.davForm = function (v) {
  const ed = el("div", "editor sync-form");
  const serverUrl = "https://dav.jianguoyun.com/dav/";
  const user = input(v.user || "", t("user name"));
  const pass = input("", v.passwordSet ? t("saved · type a new one to replace it") : t("password, or an app password"), "password");
  const phrase = input("", v.passphraseSet ? t("saved · type a new one to replace it") : t("the same on every computer"), "password");
  // what syncs (#6428, jinpwng on X): a part not ticked stays as it is on
  // each computer, and the server keeps the others' copy of it
  const [provL, prov] = tick(t("Providers"), v.providers !== false);
  const keysSay = el("div", "hint sync-keys-say", t("Every sync carries API keys; the old setting is ignored."));
  const [setL, sets] = tick(t("Settings"), v.settings !== false);
  const [agentsL, agents] = tick(t("Agents' models"), v.agents !== false);
  const [libL, lib] = tick(t("Library: instructions, MCP servers, skills, hooks, subagents and Claude plugins"), v.library !== false);
  const [skL, sk] = tick(t("Skills"), v.skills !== false);
  const [mcpL, mcp] = tick(t("MCP servers"), v.mcp !== false);
  const libShow = () => { skL.hidden = mcpL.hidden = !lib.checked; };
  libShow();
  lib.onchange = libShow;
  const [ownL, own] = tick(t("Sync only the providers' list and API keys"), !!v.providerSettingsHere);
  const keysShow = () => { keysSay.hidden = ownL.hidden = !prov.checked; };
  keysShow();
  prov.onchange = keysShow;
  const [profL, prof] = tick(t("Profiles"), v.profiles !== false);
  const [useL, use] = tick(t("Usage: this computer's calls, for the Usage page on the others"), !!v.usage);
  const siSay = el("div", "hint sync-signins-say", t("Every sync carries subscription and plugin sign-ins, sealed with the passphrase. Anyone with the passphrase and the server's file can use those accounts. An account used on two computers can be signed out on one when the other renews it."));
  const [afL, af] = tick(t("Agents' own settings: Claude Code, Codex and Pi"), !!v.agentFiles);
  const afSay = el("div", "hint sync-agentfiles-say", t("Without keys, sign-ins, models or magpie's own entries. Nothing here is taken out, and a file is copied aside before it changes."));
  const afShow = () => { afSay.hidden = !af.checked; };
  afShow();
  af.onchange = afShow;
  const what = el("div", "stack");
  what.append(provL, keysSay, setL, agentsL, libL);
  const [adv, advIn] = advFold({ cls: "advanced sync-advanced", editor: true, inner: "stack", open: v.profiles === false || v.skills === false || v.mcp === false || !!v.usage || !!v.agentFiles || !!v.providerSettingsHere });
  advIn.append(ownL, profL, skL, mcpL, useL, siSay, afL, afSay, el("div", "hint", t("Usage goes as a file a day: times, tokens, models and costs, never what was said. Turn it on on each computer that shares its own.")));
  const davFields = [...field(t("Server"), el("div", "hint", serverUrl), t("Only the official Nutstore WebDAV address is supported.")),
    ...field(t("User"), user),
    ...field(t("Password"), pass)];
  ed.append(...davFields,
    ...field(t("Passphrase"), phrase, t("The whole file is sealed with it on this computer; the server only ever sees it sealed. Keep it: without it nothing can be opened.")),
    ...field(t("What syncs"), what, t("What isn't ticked stays as it is on each computer. Keys, sign-ins and the whole file are always sealed.")),
    ...field("", adv));
  const off = v.on ? el("button", "text danger", t("Turn off")) : el("span");
  const cancel = el("button", "text", t("Cancel"));
  const copySetup = v.on ? el("button", "text sync-copy", t("Copy setup")) : el("span");
  const peek = el("button", "text sync-peek", t("Preview"));
  const save = el("button", "text primary", v.on ? t("Save") : t("Turn on"));
  const said = syncBar(ed, "", off, copySetup, el("span", "grow"), cancel, peek, save);
  const say = (msg, note) => { said(msg); ed.querySelector(".editor-error").classList.toggle("note", !!note); };
  copySetup.onclick = async () => {
    try {
      const r = await api("davsync/setup-text", {});
      await copy(r.text, t("Sync setup"), copySetup, t("Sync setup copied: the server and its password, sealed with your passphrase. On the other computer, paste it into this form and type the same passphrase."));
    } catch (e) { say(t(e.message)); }
  };
  let pasted = "";
  const fill = (s) => {
    user.value = s.user || "";
    pass.value = s.password || "";
    prov.checked = s.providers !== false;
    sets.checked = s.settings !== false;
    prof.checked = s.profiles !== false;
    agents.checked = s.agents !== false;
    lib.checked = s.library !== false;
    use.checked = !!s.usage;
    af.checked = !!s.agentFiles;
    libShow();
    keysShow();
    afShow();
    if (!prof.checked || use.checked || af.checked) adv.open = true;
  };
  const openPasted = async () => {
    if (!pasted) return true;
    if (!phrase.value) {
      say(t("Type the passphrase for the setup you pasted"));
      phrase.focus(NO_SCROLL);
      return false;
    }
    let s;
    try { s = await api("davsync/setup-open", { text: pasted, passphrase: phrase.value }); } catch (e) { say(t(e.message)); return false; }
    fill(s);
    pasted = "";
    return true;
  };
  for (const f of [user, pass, phrase]) f.addEventListener("paste", (e) => {
    const text = e.clipboardData?.getData("text") || "";
    if (text.includes("magpie-sync:")) { e.preventDefault(); pasted = text; say(t("Setup pasted: type the passphrase and save or preview"), true); }
  });
  off.onclick = async () => { syncOpen = ""; renderSync(await api("davsync/off", {}).catch(() => null) || undefined); };
  cancel.onclick = () => { syncOpen = ""; renderSync(); };
  const form = () => {
    if (pasted) return t("Type the passphrase for the setup you pasted");
    if (!phrase.value) return t("Pick a passphrase: the whole file is sealed with it");
    const outs = {};
    for (const [k, c] of [["providers", prov], ["settings", sets], ["profiles", prof]]) if (!c.checked || v[k] === false) outs[k] = c.checked;
    return { url: serverUrl, user: user.value.trim(), "password": pass.value, passphrase: phrase.value, agents: agents.checked, library: lib.checked, ...outs, ...(!sk.checked || v.skills === false ? { skills: sk.checked } : {}), ...(!mcp.checked || v.mcp === false ? { mcp: mcp.checked } : {}), ...(use.checked || v.usage ? { usage: use.checked } : {}), ...(af.checked || v.agentFiles ? { agentFiles: af.checked } : {}), ...(own.checked || v.providerSettingsHere ? { providerSettingsHere: own.checked } : {}) };
  };
  peek.onclick = async () => {
    if (!(await openPasted())) return;
    const f = form();
    if (typeof f === "string") return say(f);
    peek.classList.add("busy");
    try { askSyncPreview(await api("davsync/preview", { form: f }), () => save.click()); } catch (e) { say(t(e.message)); }
    peek.classList.remove("busy");
  };
  save.onclick = async () => {
    if (!(await openPasted())) return;
    const f = form();
    if (typeof f === "string") return say(f);
    save.classList.add("busy");
    try {
      const r = await api("davsync/save", f);
      if (!r.error) syncOpen = "";
      renderSync(r);
      if (r.error) return;
      refreshAfterSync();
    } catch (e) {
      save.classList.remove("busy");
      say(e.message);
    }
  };
  return ed;
};

// libraryParts: Export's and Import's Advanced, the library's skills and
// MCP servers each left out on its own (GenevaVelm7852 on X: Ubuntu and
// Windows 11, each with servers of its own); one left out of an import
// stays as it is here. Skills and MCP servers are shown while the library is
// ticked; more is Export's Move the sign-ins tick, kept shown in the fold
// even when the library is unticked.
function libraryParts(lib, more) {
  const [skL, sk] = tick(t("Skills"), true);
  const [mcpL, mcp] = tick(t("MCP servers"), true);
  const [adv, inner] = advFold({ cls: "advanced sync-library-parts", editor: true, inner: "stack" });
  inner.append(skL, mcpL);
  if (more) inner.append(more.label);
  const show = () => {
    skL.hidden = mcpL.hidden = !lib.checked;
    if (more) more.label.hidden = false;
    adv.hidden = !lib.checked && !more;
  };
  show();
  lib.onchange = show;
  more?.on.addEventListener("change", show);
  return [adv, sk, mcp];
}

window.exportForm = function () {
  const ed = el("div", "editor sync-form");
  const p1 = input("", t("passphrase"), "password");
  const p2 = input("", t("again"), "password");
  const [libL, lib] = tick(t("With the library: instructions, MCP servers, skills, hooks, subagents and Claude plugins"), true);
  const [useL, use] = tick(t("With the usage history"), true);
  // the agents' own settings: off unless picked, never a key or magpie's own
  const [afL, af] = tick(t("With the agents' own settings: Claude Code, Codex and Pi"), false);
  const what = el("div", "stack");
  what.append(libL, useL, afL);
  // moving the sign-ins a copy can't carry: this computer lets them go
  // once the file is written (EKvan on Discord)
  const [mvL, mv] = tick(t("Move the sign-ins that work on one computer at a time into the file: this computer stops using them"), false);
  mvL.classList.add("sync-move-signins");
  const [libAdv, sk, mcp] = libraryParts(lib, { label: mvL, on: mv });
  const passF = field(t("Passphrase"), p1, t("Needed to open the file: all keys and sign-ins are in it, sealed. Anyone with the file and the passphrase can use those accounts, so pick a strong one."));
  ed.append(...passF, ...field("", p2), ...field("", what), libAdv);
  const go = el("button", "text primary", t("Export"));
  const cancel = el("button", "text", t("Cancel"));
  const say = syncBar(ed, "", el("span", "grow"), cancel, go);
  cancel.onclick = () => { syncOpen = ""; renderSync(); };
  go.onclick = async () => {
    if (!p1.value) return say(t("Pick a passphrase: the file is sealed with it"));
    if (p1.value !== p2.value) return say(t("The two passphrases differ"));
    go.classList.add("busy");
    try {
      const r = await api("backup/export", { pass: p1.value, library: lib.checked, skills: sk.checked, mcp: mcp.checked, usage: use.checked, moveSignIns: mv.checked, agentFiles: af.checked });
      ed.replaceChildren(el("div", "done", t("Saved to {path}", { path: r.path })));
      if (r.signInsMoved?.length) ed.append(el("div", "done", t("Moved into the file: the sign-ins of {names}. This computer no longer uses them. Import the file on one computer only.", { names: r.signInsMoved.join(t(", ")) })));
      // a sign-in its vendor lets one computer use stays here (#5583)
      if (r.signInsStay?.length) ed.append(el("div", "done", t("Not in the file: the sign-ins of {names}. Each works on one computer at a time, so they stay signed in here. To take them along, export with Advanced › Move the sign-ins ticked.", { names: r.signInsStay.join(t(", ")) })));
      // taken from the vendor's app here: renewed only from it, so never
      // moved (EKvan on Discord)
      if (r.signInsLocal?.length) ed.append(el("div", "done", t("{names}: the sign-ins taken from the vendor's app on this computer renew only from that app, so they stay here. On the other computer, sign in to them in Providers › Add a provider, with the browser or with the app there.", { names: r.signInsLocal.join(t(", ")) })));
    } catch (e) {
      go.classList.remove("busy");
      say(e.message);
    }
  };
  return ed;
};

// signInsSaid: what putting a backup's sign-ins in did, as lines
window.signInsSaid = function (r) {
  const lines = [t("Sign-ins: {added} added, {updated} updated, {kept} kept as they are here", { added: r.added || 0, updated: r.updated || 0, kept: r.kept || 0 })];
  if (r.kept) lines.push(t("One kept as it is here was renewed later here, or is the account the agent itself is signed in with."));
  if (r.codex) lines.push(t("Codex is signed in with the backup's account."));
  // left on the computer the file came from: their vendor lets one
  // computer use a sign-in (#5583), so they are signed in to here
  if (r.stay?.length) lines.push(t("Not in the file: the sign-ins of {names}. Each works on one computer at a time, so they are still signed in on the computer the file was made on. To use them here, export there with Advanced › Move the sign-ins ticked, or sign in to them in Providers › Add a provider.", { names: r.stay.join(t(", ")) }));
  if (r.local?.length) lines.push(t("{names}: the sign-ins taken from the vendor's app on the computer the file was made on renew only from that app, so they don't last here. Sign in to them here in Providers › Add a provider, with the browser or with the app on this computer.", { names: r.local.join(t(", ")) }));
  return lines;
};

window.importForm = function () {
  const ed = el("div", "editor sync-form");
  let data = "";
  const file = el("input");
  file.type = "file";
  file.accept = ".magpie-backup";
  file.hidden = true;
  const name = el("span", "fname", t("No file chosen"));
  const pick = el("button", "text", t("Choose…"));
  pick.onclick = () => file.click();
  file.onchange = async () => {
    const f = file.files[0];
    if (!f) return;
    // as base64 in JSON: the app's web view drops a File sent as the body
    const bytes = new Uint8Array(await f.arrayBuffer());
    let bin = "";
    for (let i = 0; i < bytes.length; i += 0x8000) bin += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
    data = btoa(bin);
    name.textContent = f.name;
  };
  const pf = el("div", "pair");
  pf.append(name, pick, file);
  const pass = input("", t("passphrase"), "password");
  const [agentsL, agents] = tick(t("Set the agents' models too"), true);
  const [libL, lib] = tick(t("Bring in the library too: instructions, MCP servers, skills, hooks, subagents and Claude plugins"), true);
  const [useL, use] = tick(t("Bring in the usage history too, merged with the one here"), true);
  const [afL, af] = tick(t("Bring in the agents' own settings too, when the file has them"), true);
  const what = el("div", "stack");
  what.append(agentsL, libL, useL, afL);
  const [libAdv, sk, mcp] = libraryParts(lib);
  ed.append(...field(t("File"), pf), ...field(t("Passphrase"), pass), ...field("", what, t("Providers with the same id are replaced; one that came without a key keeps the key it has here. The library replaces the one here, which is kept with its backups.")), libAdv);
  const go = el("button", "text primary", t("Import"));
  const cancel = el("button", "text", t("Cancel"));
  const say = syncBar(ed, "", el("span", "grow"), cancel, go);
  cancel.onclick = () => { syncOpen = ""; renderSync(); };
  go.onclick = async () => {
    if (!data) return say(t("Choose a file first"));
    go.classList.add("busy");
    try {
      const r = await api("backup/import", { data, pass: pass.value, agents: agents.checked, library: lib.checked, skills: sk.checked, mcp: mcp.checked, usage: use.checked, agentFiles: af.checked });
      const lines = [t("Providers: {added} added, {replaced} replaced; {profiles} profiles; {agents} agent settings changed", { added: r.Added, replaced: r.Replaced, profiles: r.Profiles, agents: r.Agents })];
      if (r.NeedKey?.length) lines.push(t("Needs a key: {names}", { names: r.NeedKey.join(", ") }));
      if (r.SignIns) lines.push(...signInsSaid(r.SignIns));
      // a backup carries a subscription's settings, and its sign-ins
      if (r.SignIn?.length) lines.push(t("This backup's settings use {names}, which isn't signed in on this computer, and the backup has no sign-in for it. To use it here, sign in in Providers › Add a provider; if you don't, nothing needs doing.", { names: subNames(r.SignIn) }));
      if (r.Plugins?.length) lines.push(t("Plugins added: {names}", { names: r.Plugins.join(", ") }));
      for (const [spec, error] of Object.entries(r.PluginErrors || {})) lines.push(t("Couldn't add the plugin {spec}: {error}", { spec, error }));
      if (r.Library) lines.push(t("Library brought in and written into the agents"));
      if (r.Usage != null) lines.push(t("Usage history: {n} calls added", { n: r.Usage }));
      for (const p of r.LibraryProblems || []) lines.push(t("{agent} couldn't get {what}: {error}", { agent: p.agent, what: p.what, error: p.error }));
      const ar = r.AgentFiles, agentName = (id) => ({ claude: "Claude Code", codex: "Codex", pi: "Pi" })[id] || state?.agents?.find((a) => a.id === id)?.name || id;
      const names = ar?.written?.map(agentName).join(t(", "));
      if (names) lines.push(ar.backup ? t("Agents' settings put in: {names}. The files as they were are in {path}", { names, path: ar.backup }) : t("Agents' settings put in: {names}", { names }));
      else if (ar) lines.push(t("Agents' settings: the same as here"));
      for (const p of ar?.problems || []) lines.push(t("{agent}'s settings couldn't be put in: {error}", { agent: agentName(p.agent), error: p.error }));
      ed.replaceChildren(...lines.map((l) => el("div", "done", l)));
      refreshAfterSync();
    } catch (e) {
      go.classList.remove("busy");
      say(e.message);
    }
  };
  return ed;
};

// askRestore asks before the server's setup replaces this computer's
// (#847); what is here is kept, and the notice it leaves can undo it.
window.askRestore = function (v, parts) {
  const ed = el("div", "editor restore-ask");
  const head = el("div", "ehead");
  head.append(el("b", "", t("Restore from the server?")));
  ed.append(head);
  const goes = ["providers", "settings", "profiles", "agents", "library"].filter((p) => v[p] !== false);
  ed.append(el("p", "lib-confirm", t("This computer's {parts} become the ones on the server, as your other computers last synced them. Whatever was changed here since is replaced.", { parts: parts(goes) })));
  ed.append(el("p", "lib-confirm", t("What is here now is sealed into the sync folder first, and Undo puts it back.")));
  const err = el("p", "editor-error", "");
  ed.append(err);
  const bar = el("div", "bar");
  const go = el("button", "text primary danger-fill", t("Restore setup"));
  go.onclick = async (e) => {
    e.stopPropagation();
    go.disabled = true;
    go.classList.add("busy");
    try {
      const r = await api("davsync/restore", {});
      closeConfirmAsk();
      renderSync(r);
      if (r.error) return;
      if (r.brought?.length) refreshAfterSync();
      else status(t("This computer's setup is already the server's: nothing to restore"), "ok");
    } catch (x) {
      go.disabled = false;
      go.classList.remove("busy");
      err.textContent = x.message;
    }
  };
  const cancel = el("button", "text", t("Cancel"));
  cancel.onclick = cancelAsk;
  bar.append(el("span", "grow"), cancel, go);
  ed.append(bar);
  confirmAsk = ed;
  openModal(ed);
  $("#modal").classList.add("lib");
  cancel.focus(NO_SCROLL);
};

// askUpload asks before this computer's setup replaces a server file that
// isn't a backup; the server's file is kept in the sync folder first.
window.askUpload = function (f) {
  const ed = el("div", "editor restore-ask upload-ask");
  const head = el("div", "ehead");
  head.append(el("b", "", t("Replace the file on the server?")));
  ed.append(head);
  ed.append(el("p", "lib-confirm", t("This computer's setup goes up in place of the file on the server, and your other computers sync with it from then on.")));
  if (f.what === "cut") ed.append(el("p", "lib-confirm", t("What another computer wrote into that file and has nowhere else is lost. If one of them synced it last, Sync now there may rebuild it instead.")));
  ed.append(el("p", "lib-confirm", t("The file on the server is kept in the sync folder first.")));
  const err = el("p", "editor-error", "");
  ed.append(err);
  const bar = el("div", "bar");
  const go = el("button", "text primary danger-fill", t("Upload this computer's setup"));
  go.onclick = async (e) => {
    e.stopPropagation();
    go.disabled = true;
    go.classList.add("busy");
    try {
      const r = await api("davsync/upload", {});
      closeConfirmAsk();
      renderSync(r);
    } catch (x) {
      go.disabled = false;
      go.classList.remove("busy");
      err.textContent = x.message;
    }
  };
  const cancel = el("button", "text", t("Cancel"));
  cancel.onclick = cancelAsk;
  bar.append(el("span", "grow"), cancel, go);
  ed.append(bar);
  confirmAsk = ed;
  openModal(ed);
  $("#modal").classList.add("lib");
  cancel.focus(NO_SCROLL);
};

// askSyncPreview shows what syncing now would do (#6428, jinpwng on X),
// nothing done yet: what comes here, what goes to the server, and what
// stays as it is. go is the form's save, when the preview is of a setup
// not saved yet; otherwise the sync shown is the one run, or none.
window.askSyncPreview = function (plan, go) {
  const ed = el("div", "editor restore-ask sync-preview");
  const draw = (plan, note) => {
    ed.replaceChildren();
    const head = el("div", "ehead");
    head.append(el("b", "", t("Preview of the sync")));
    ed.append(head);
    const by = (d) => (plan.parts ?? []).filter((p) => p.do === d);
    const items = (p) => {
      const list = el("div", "sync-items");
      const shown = (p.items || []).slice(0, 8);
      for (const it of shown) {
        const r = el("div", "sync-item");
        r.append(el("span", "", it.name || t(it.kind)), el("span", "sub", t({ added: "added", removed: "removed", changed: "changed" }[it.change] || it.change)));
        list.append(r);
      }
      if ((p.items || []).length > shown.length) list.append(el("div", "sub", t("and {n} more", { n: p.items.length - shown.length })));
      return list;
    };
    const ins = by("in"), ups = by("up");
    if (plan.empty) ed.append(el("p", "lib-confirm", t("The server has no backup yet: this computer's setup goes up.")));
    for (const p of ins) {
      ed.append(el("p", "lib-confirm", t("Comes here from the server: {part}", { part: syncParts([p.part]) })));
      if (p.replaces) ed.append(el("p", "lib-confirm sub", t("It was changed here too: the server's newer one replaces it, and what is here is kept in the sync folder first.")));
      if (p.items?.length) ed.append(items(p));
    }
    for (const p of ups) {
      ed.append(el("p", "lib-confirm", t("Goes to the server from here: {part}", { part: syncParts([p.part]) })));
      if (!plan.empty && p.items?.length) ed.append(items(p));
    }
    if (plan.signIns) ed.append(el("p", "lib-confirm", t("Sign-ins: {n} change here", { n: plan.signIns })));
    if (plan.pluginsGone?.length) ed.append(el("p", "lib-confirm", t("Plugins removed here, as another computer removed them: {names}", { names: plan.pluginsGone.join(", ") })));
    const nothing = !ins.length && !ups.length && !plan.signIns && !plan.pluginsGone?.length;
    if (nothing) ed.append(el("p", "lib-confirm", t("Nothing to sync: this computer and the server are the same.")));
    const same = by("same").map((p) => p.part), off = by("off").map((p) => p.part);
    if (same.length && !nothing) ed.append(el("p", "lib-confirm sub", t("Already the same: {parts}", { parts: syncParts(same) })));
    if (off.length) ed.append(el("p", "lib-confirm sub", t("Stays as it is on each computer: {parts}", { parts: syncParts(off) })));
    const err = el("p", "editor-error", note || "");
    err.setAttribute("role", "alert");
    ed.append(err);
    const bar = el("div", "bar");
    const cancel = el("button", "text", t(nothing && !go ? "Close" : "Cancel"));
    cancel.onclick = cancelAsk;
    bar.append(el("span", "grow"), cancel);
    if (go || !nothing) {
      const ok = el("button", "text primary", t(go ? "Save and sync" : "Sync now"));
      ok.onclick = async (e) => {
        e.stopPropagation();
        if (go) { closeConfirmAsk(); go(); return; }
        ok.disabled = true;
        ok.classList.add("busy");
        try {
          const r = await api("davsync/sync-previewed", { token: plan.token });
          closeConfirmAsk();
          renderSync(r);
          if (!r.error) refreshAfterSync();
        } catch (x) {
          // the server or this computer changed since: shown again, as it is now
          try { draw(await api("davsync/preview", {}), t(x.message)); } catch (y) { ok.disabled = false; ok.classList.remove("busy"); err.textContent = t(y.message); }
        }
      };
      bar.append(ok);
    }
    ed.append(bar);
    cancel.focus(NO_SCROLL);
  };
  draw(plan);
  confirmAsk = ed;
  openModal(ed);
  $("#modal").classList.add("lib");
  ed.querySelector(".bar .text")?.focus(NO_SCROLL);
};

// askUndoSync asks before the parts the last sync brought in go back to
// how they were on this computer (#6428). A part changed here since is
// named, and written over only when asked again.
window.askUndoSync = function (v) {
  const ed = el("div", "editor restore-ask sync-undo-ask");
  const head = el("div", "ehead");
  head.append(el("b", "", t("Undo the last sync?")));
  ed.append(head);
  const a = v.applied;
  ed.append(el("p", "lib-confirm", t("This computer's {parts} go back to how they were before the sync {when}. The server and your other computers keep theirs.", { parts: syncParts(a.parts), when: syncWhen(a.at) })));
  ed.append(el("p", "lib-confirm", t("What is here now is kept in the sync folder first.")));
  const err = el("p", "editor-error", "");
  err.setAttribute("role", "alert");
  ed.append(err);
  const bar = el("div", "bar");
  const go = el("button", "text primary danger-fill", t("Undo sync"));
  let force = false;
  go.onclick = async (e) => {
    e.stopPropagation();
    go.disabled = true;
    go.classList.add("busy");
    try {
      const r = await api("davsync/undo-sync", { force });
      closeConfirmAsk();
      renderSync(r);
      refreshAfterSync();
    } catch (x) {
      go.disabled = false;
      go.classList.remove("busy");
      if (x.changed?.length) {
        force = true;
        err.classList.add("note");
        err.textContent = t("{parts} changed here since the sync. Undoing replaces those changes too.", { parts: syncParts(x.changed) });
        go.textContent = t("Undo anyway");
      } else err.textContent = t(x.message);
    }
  };
  const cancel = el("button", "text", t("Cancel"));
  cancel.onclick = cancelAsk;
  bar.append(el("span", "grow"), cancel, go);
  ed.append(bar);
  confirmAsk = ed;
  openModal(ed);
  $("#modal").classList.add("lib");
  cancel.focus(NO_SCROLL);
};

// askPreviewRows draws Settings › Sync's Preview a sync, and Undo the last
// sync while there is one to undo (#6428), into at: renderSync's place for
// them, kept here so the core weighs nothing more. Under sub, the sync's
// line, it says which parts each computer keeps as it is.
// askOwnRow: the agent fields set back here after a sync changed them
// (hayden4608), in place of at, with Follow the others giving them back to
// sync.
window.askOwnRow = function (at, v) {
  const fields = v.own.map((f) => t("{agent} {field}", { agent: f.agent, field: t(f.field) })).join(t(", "));
  const r = el("div", "row pref"), who = el("div", "who"), val = el("div", "val"), follow = el("button", "text", t("Follow the others"));
  who.append(el("div", "name", t("Kept on this computer")), el("div", "sub wraps sync-own", t("{fields}: set back here after a sync changed them, so they stay as picked here.", { fields })));
  follow.onclick = async () => {
    follow.classList.add("busy");
    renderSync(await api("davsync/follow", {}).catch((x) => ({ ...v, error: x.message })));
    refreshAfterSync();
  };
  val.append(follow);
  r.append(who, val);
  at.replaceWith(r);
};

window.askPreviewRows = function (at, v, sub) {
  const left = ["providers", "settings", "profiles", "agents", "library"].filter((p) => v[p] === false);
  if (left.length) sub.after(el("div", "sub wraps sync-left", t("Stays as it is on each computer: {parts}", { parts: syncParts(left) })));
  // the library's files too big to sync, and skills a sync couldn't fetch
  // from their source here: said, never a silent success (#5715)
  const lib = [v.libraryLeft?.length && t("Files too big to sync stay on this computer only, in: {names}", { names: v.libraryLeft.join(t(", ")) }), ...v.libraryProblems || []].filter(Boolean);
  if (!v.error && lib.length) {
    const d = el("div", "sub bad wraps sync-lib");
    for (const l of lib) d.append(el("div", "", l));
    sub.after(d);
  }
  const plugins = Object.entries(v.pluginProblems || {}).map(([spec, error]) => t("Couldn't add the plugin {spec}: {error}", { spec, error }));
  if (!v.error && plugins.length) {
    const d = el("div", "sub bad wraps sync-plugin-problems");
    for (const l of plugins) d.append(el("div", "", l));
    sub.after(d);
  }
  const row = (name, sub, b, cls) => {
    const r = el("div", "row pref wraps " + cls), who = el("div", "who"), val = el("div", "val");
    who.append(el("div", "name", name), el("div", "sub", sub));
    val.append(b);
    r.append(who, val);
    at.append(r);
  };
  const peek = el("button", "text", t("Preview…"));
  peek.onclick = async () => {
    peek.classList.add("busy");
    try { askSyncPreview(await api("davsync/preview", {})); } catch (x) { status(t(x.message), "err"); }
    peek.classList.remove("busy");
  };
  row(t("Preview a sync"), t("What syncing now would change, here and on the server. Nothing changes until you sync."), peek, "sync-preview-row");
  if (v.applied?.parts?.length) {
    const undo = el("button", "text", t("Undo…"));
    undo.onclick = () => askUndoSync(v);
    row(t("Undo the last sync"), t("It brought {parts} here {when}. Undo puts back what was here before, on this computer only.", { parts: syncParts(v.applied.parts), when: syncWhen(v.applied.at) }), undo, "sync-undo-row");
  }
};
