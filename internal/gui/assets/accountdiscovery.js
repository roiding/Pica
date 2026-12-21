// Settings' Open sign-in pages in the browser (max2020 on Discord), drawn
// by app.js's renderSettings through modDraw when Settings shows it.
window.renderSignInOpen = function (s, keep) {
  const box = $("#signInOpenList");
  const row = el("div", "row pref");
  row.id = "signInOpenRow";
  const who = el("div", "who");
  who.append(el("div", "name", t("Open sign-in pages in the browser")),
    el("div", "sub", t("Adding an account opens its sign-in page in your default browser. Off, magpie only shows the link, to copy into the browser you sign in with")));
  const val = el("div", "val");
  val.append(segsOO(!s.signInLinkOnly, (v) => savePrefs({ ...keep, signInLinkOnly: !v })));
  row.append(who, val);
  box.replaceChildren(row);
};
