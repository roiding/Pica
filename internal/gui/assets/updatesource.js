// Settings' Download source, drawn here so it weighs nothing on the core;
// it says what the source and optional mirror do
window.setUpdateMirror = function (mirror) {
  return writingPrefs(api("settings/update-mirror", { mirror }))
    .then((ns) => { prefs = ns; mirrorEditing = false; mirrorDraft = mirrorErr = ""; renderSettings(); status(t("Saved"), "ok", 1500); return ns; });
};
// Use a mirror… and Change open the field from mirroredit.js
const editMirror = (r, s, v) => import("./mirroredit.js").then(() => { mirrorEditing = true; mirrorDraft = v; renderUpdateMirror(r, s); }, statusErr);
window.renderUpdateMirror = function (r, s) {
  r.classList.add("update-mirror-row");
  const who = r.querySelector(".who"), val = r.querySelector(".val");
  // the value is centred and moves as the field opens: the click hold
  // keeps the row in place instead (#6739)
  val.dataset.unrolls = "";
  who.querySelector(".sub")?.remove();
  val.replaceChildren();
  const sub = el("div", "sub");
  who.append(sub);
  const m = s.updateMirror || "";
  sub.textContent = mirrorErr || (m ? t("Updates come from Pica's GitHub Releases through this mirror, each checked against GitHub's SHA-256 digest")
    : t("Updates come from Pica's GitHub Releases, each checked against GitHub's SHA-256 digest; a mirror can stand in for GitHub where it is slow"));
  // Pica documents its release mirror here
  const more = el("button", "sub-more", t("How mirrors work"));
  more.onclick = () => api("open", { url: "https://github.com/roiding/Pica/releases" }).catch(() => {});
  sub.append(" ", more);
  sub.classList.toggle("err", !!mirrorErr);
  sub.title = t("A mirror is untrusted: a file whose SHA-256 does not match GitHub's asset digest is not installed.");
  if (mirrorEditing) return mirrorEdit(r, s, sub, val);
  if (m) {
    const official = el("button", "text", t("Remove mirror"));
    official.onclick = () => setUpdateMirror("").catch(statusTErr);
    const change = el("button", "text", t("Change"));
    change.onclick = () => editMirror(r, s, m);
    val.append(el("code", "", m), change, official);
  } else {
    const add = el("button", "text", t("Use a mirror…"));
    add.onclick = () => editMirror(r, s, "");
    val.append(el("code", "", "github.com"), add);
  }
};

// the header's Update pill hidden by its × for 3 days, across the releases
// out meanwhile (u.quiet): the row says so and offers it back
window.pillQuiet = function (pill, s) {
  if (s.noUpdatePill) return;
  api(updatePath("update")).then((u) => {
    if (!pill.isConnected || !u?.quiet) return;
    pill.querySelector(".sub").textContent = t("Hidden for 3 days");
    const back = el("button", "text", t("Show again"));
    back.onclick = () => skipUpdate("");
    pill.querySelector(".val").prepend(back);
  }, () => {});
};
// in a container, the update webhook under Advanced after the page's list,
// drawn by updatehook.js; out of one, none (and an old one goes)
window.hookFold = function (about, s) {
  if (!s.updateHookShow) return about.parentNode.querySelector(":scope > .update-hook-fold")?.remove();
  import("./updatehook.js").then(() => about.isConnected && drawHookFold(about, s), statusErr);
};
