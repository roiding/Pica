// The middleware scope form below the Options JSON: six dimensions, OR
// inside one, AND across them. The JSON stays the source of truth: this
// only writes options.scope and keeps every other field the plugin owns.
(() => {
  const DIMENSIONS = [
    { key: "providers", label: "Providers", kind: "providers", head: "Providers this middleware runs on", placeholder: "Any provider", empty: "No providers yet", note: "Type a provider's name or id; its icon marks one magpie has." },
    { key: "groups", label: "Routing groups", kind: "groups", head: "Routing groups this middleware runs on", placeholder: "Any routing group", empty: "No routing groups yet", note: "Type a group's name or id." },
    { key: "models", label: "Models", kind: "models", head: "Models this middleware runs on", placeholder: "Any model", empty: "No models yet", note: "Type a model's name or id; a served model's id may be provider/model." },
    { key: "agents", label: "Clients", kind: "agents", head: "Clients this middleware runs on", placeholder: "Any client", empty: "No clients yet", note: "Type a client's name or id, as magpie names it." },
    { key: "keys", label: "Gateway keys", kind: "keys", head: "Gateway keys this middleware runs on", placeholder: "Any gateway key", empty: "No gateway keys yet", note: "Type a key's name or id; a key's value is never shown here." },
    { key: "protocols", label: "Protocols", kind: "protocols", head: "Protocols this middleware runs on", placeholder: "Any protocol", empty: "No protocols", note: "Type a protocol's id, such as chat or anthropic." },
  ];
  const PROTOCOLS = [
    ["chat", "OpenAI", "Chat Completions"],
    ["responses", "Responses", "OpenAI Responses"],
    ["anthropic", "Anthropic", "Anthropic Messages"],
    ["gemini", "Gemini", "Gemini generateContent"],
    ["decide", "System One", "A decision API"],
  ];
  const values = (raw) => {
    if (raw == null) return [];
    const list = Array.isArray(raw) ? raw : [raw];
    return [...new Set(list.filter((v) => typeof v === "string" && v.trim()).map((v) => v.trim()))];
  };
  const names = (items, value) => {
    const seen = new Set();
    const out = [];
    for (const v of value) {
      const x = items.find((item) => item.id === v);
      const name = x?.name || v;
      if (seen.has(name.toLowerCase())) continue;
      seen.add(name.toLowerCase());
      out.push({ id: v, name, icon: x?.icon });
    }
    return out;
  };
  const custom = (items, value) => items.concat(value.filter((v) => !items.some((x) => x.id === v)).map((v) => ({ id: v, name: v, icon: "generic" })));
  const sources = () => {
    const p = providers || {};
    const gs = typeof groupsState === "object" && groupsState ? groupsState : {};
    const served = p.providers || [];
    const groupList = state?.jsGroupList || [];
    return {
      providers: served.map((x) => ({ id: x.id, name: x.name || x.id, icon: x.icon })),
      groups: groupList.map((x) => ({ id: x.id, name: x.name || x.id, icon: x.icon })).concat((gs.groups || []).map((x) => ({ id: x.id || (x.ref || "").replace(/^group\//, ""), name: x.name || x.id, icon: "generic" }))),
      models: (p.providers || []).flatMap((x) => (x.models || []).map((m) => ({ id: m.id, name: m.name || m.id, icon: x.icon }))).concat((gs.models || []).map((m) => ({ id: m.id, name: m.name || m.id, icon: m.icon }))),
      agents: (typeof state === "object" && state ? state.agents || [] : []).map((a) => ({ id: a.id, name: a.name || a.id, icon: a.icon })).concat(typeof SUBS === "undefined" ? [] : SUBS.map((s) => ({ id: s.agent, name: t(s.name), icon: s.icon }))),
      keys: (state?.mwKeys || []).concat((gs.gatewayKeys || []).map((x) => ({ id: x.id, name: x.name || x.masked || x.id, icon: "generic" }))),
      protocols: PROTOCOLS.map(([id, name, note]) => ({ id, name: t(name), note: t(note), icon: "generic" })),
    };
  };
  const source = (kind, value) => {
    const all = sources()[kind] || [];
    return custom(all, value.filter((v) => !all.some((x) => x.id === v)));
  };
  const load = async (kind, field, draw) => {
    if (kind !== "groups" && kind !== "keys") return;
    const path = kind === "groups" ? "groups" : "caller-keys";
    try {
      const data = await api(path);
      if (!field.isConnected) return;
      if (kind === "groups") {
        state.jsGroupList = (data?.groups || [])
          .filter((g) => typeof g.id === "string" && g.id)
          .map((g) => ({ id: g.id, name: g.name || g.id, icon: g.icon }));
      } else {
        state.mwKeys = (data?.keys || [])
          .filter((k) => typeof k.id === "string" && k.id)
          .map((k) => ({ id: k.id, name: k.name || k.masked || k.id, icon: "generic" }));
      }
      draw();
    } catch {}
  };
  const sets = { groups: ["jsGroupList"], keys: ["mwKeys"] };
  const loading = new Set();

  window.picaMiddlewareScope = function (box, scope, picked, change) {
    const draft = {};
    for (const d of DIMENSIONS) draft[d.key] = values(scope?.[d.key]);
    box.replaceChildren();
    const redraw = [];
    for (const d of DIMENSIONS) {
      const wanted = sets[d.kind] || [];
      const line = el("div", "mw-scope-line");
      const label = el("span", "mw-scope-label", t(d.label));
      const field = el("div", "mw-scope-field");
      const draw = () => {
        const items = names(source(d.kind, draft[d.key]), draft[d.key]);
        if (d.kind === "protocols") {
          const b = el("button", "text mw-scope-menu", items.length ? items.map((x) => x.name).join(t(", ")) : t(d.placeholder));
          b.type = "button";
          menuOpener(b);
          b.title = t(d.note);
          b.onclick = (ev) => {
            ev.stopPropagation();
            openProtoMenu(b, source(d.kind, draft[d.key]), draft[d.key], (values) => { draft[d.key] = values; draw(); picked(); change(); }, t(d.head), "mw-scope-opts", "left", true);
          };
          field.replaceChildren(b);
        } else {
          provCombo("provField", field, {
            items: source(d.kind, draft[d.key]), value: draft[d.key], label: d.head, placeholder: d.placeholder, empty: d.empty,
            pick: (values) => { draft[d.key] = values; picked(); change(); },
          });
        }
      };
      draw();
      redraw.push(draw);
      if (wanted.some((key) => !state?.[key]) && !loading.has(d.kind)) {
        loading.add(d.kind);
        load(d.kind, field, draw).finally(() => loading.delete(d.kind));
      }
      const note = el("span", "mw-scope-note", t(d.note));
      line.append(label, field, note);
      box.append(line);
    }
    return {
      value() {
        const out = {};
        for (const d of DIMENSIONS) if (draft[d.key].length) out[d.key] = [...draft[d.key]];
        return out;
      },
      sync(raw) {
        for (const d of DIMENSIONS) draft[d.key] = values(raw?.[d.key]);
        redraw.forEach((draw) => draw());
      },
    };
  };
})();
