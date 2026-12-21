// One-time first-run chooser for Magpie configuration files. It reads
// /api/magpie-import and copies only the files the user ticks; Pica's
// Go side never writes to Magpie's folder and never overwrites a Pica
// file. app.js imports this only when /api/state offers an import.
window.magpieImportAsk = function (info) {
  if (!$("#modal").hidden) return;
  const ed = el("div", "editor");
  const head = el("div", "ehead");
  head.append(el("b", "", t("Import Magpie configuration")));
  ed.append(head);
  ed.append(el("p", "lib-confirm", t("Choose the files to copy from {source}. Pica never changes Magpie, never overwrites an existing Pica file, and does not take over your agents.", { source: info.source })));
  const picks = new Set();
  for (const c of info.candidates) {
    if (!c.exists) continue;
    const row = el("label", "tick");
    const box = el("input");
    box.type = "checkbox";
    box.disabled = !!c.destination;
    box.onchange = () => { if (box.checked) picks.add(c.name); else picks.delete(c.name); };
    row.append(box, el("span", "", c.name + (c.destination ? " · " + t("Pica already has this file") : "")));
    ed.append(row);
  }
  const bar = el("div", "bar");
  const later = el("button", "text", t("Not now"));
  later.onclick = async (e) => {
    e.stopPropagation();
    try { await api("magpie-import", { dismiss: true }); } catch (err) { return statusErr(err); }
    closeConfirmAsk();
  };
  const ok = el("button", "text primary", t("Import selected"));
  ok.onclick = async (e) => {
    e.stopPropagation();
    try {
      const result = await api("magpie-import", { names: [...picks] });
      const parts = [
        ...(result.imported || []).map((f) => t("Imported {name}", { name: f.name })),
        ...(result.conflict || []).map((f) => t("Skipped {name}: {why}", { name: f.name, why: f.why })),
        ...(result.skipped || []).filter((f) => f.why !== "not selected").map((f) => t("Skipped {name}: {why}", { name: f.name, why: f.why })),
      ];
      status(parts.join(" · ") || t("Nothing imported"), "ok", 5000);
    } catch (err) { return statusErr(err); }
    closeConfirmAsk();
  };
  bar.append(el("span", "grow"), later, ok);
  ed.append(bar);
  confirmAsk = ed;
  openModal(ed);
  $("#modal").classList.add("lib");
  ok.focus(NO_SCROLL);
};
