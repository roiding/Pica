const unmovedSaid = {};

function moveWhy(move, provider) {
  const args = move.why?.args || {};
  switch (move.why?.code) {
    case "offline": return t("magpie couldn't reach npm to install the plugin. Check the network or proxy, then try again.");
    case "install": return t("npm couldn't install the plugin: {line}", { line: args.line });
    case "lapsed": return t("every {name} account needs signing in again. Sign one in above, then move.", { name: provider.name });
    case "unserved": return args.user
      ? t("the plugin doesn't serve {models} for {user}, though the built-in does. Untick them under Models, or keep the built-in.", { models: args.models, user: shownText(provider, args.user) })
      : t("the plugin doesn't serve {models}. Untick them under Models, or keep the built-in.", { models: args.models });
    case "account": return t("{user} doesn't work through the plugin: {error}", { user: shownText(provider, args.user), error: args.error });
  }
  return move.error || "";
}

window.unmovedLine = function (provider) {
  const said = unmovedSaid[provider.id];
  const why = said?.why || moveWhy(provider, provider);
  const button = el("button", "text action", said?.busy || (why ? t("Try again") : t("Move to the plugin")));
  button.title = provider.package;
  button.disabled = button.classList.toggle("busy", !!said?.busy);
  button.onclick = async () => {
    unmovedSaid[provider.id] = { busy: t("Installing the plugin and checking each account…") };
    renderMovable();
    try {
      providers = await api("provider/move", { id: provider.id });
      delete unmovedSaid[provider.id];
      renderProviders();
      await movedSay(provider);
    } catch (error) {
      unmovedSaid[provider.id] = { why: moveWhy({ why: error.why, error: error.message }, provider) };
      renderMovable();
    }
  };
  const card = depLine("unmoved", t("{name}'s built-in subscription is retired, and its accounts haven't moved to its plugin yet", { name: provider.name }), why ? t("Nothing serves them until they move: {error}", { error: why }) : t("Nothing serves them until they move. Moving keeps your accounts, models and agents as they are."), button);
  card.dataset.id = provider.id;
  return card;
};

window.renderMove = function (provider) {
  const move = provider.move;
  const onPlugin = move.state === "plugin";
  const box = el("div", "stack move");
  box.append(el("div", "", onPlugin
    ? t("The community {name} plugin, with the accounts you had here.", { name: provider.name })
    : t("magpie's built-in · or the community {name} plugin, with the same accounts", { name: provider.name })));
  box.lastChild.title = move.package;
  if (onPlugin) {
    box.append(el("div", "hint", t("magpie's built-in is retired, so this subscription stays on its plugin.")));
    return box;
  }
  box.append(el("div", "dep-note", t("Moving keeps your accounts, models and agents as they are.")));
  const error = el("div", "move-why");
  error.setAttribute("role", "alert");
  const why = moveWhy(move, provider);
  if (why) error.textContent = t("It stays built-in: {error}", { error: why });
  const button = el("button", "text action", why ? t("Try again") : t("Move to the plugin"));
  button.onclick = async () => {
    button.disabled = true;
    button.classList.add("busy");
    button.textContent = t("Installing the plugin and checking each account…");
    try {
      const picks = draft && editing === provider.id ? chosenIds() : null;
      const saved = pickedOf(provider);
      const changed = picks && (picks.length !== saved.length || picks.some((id) => !saved.includes(id)));
      providers = await api("provider/move", changed ? { id: provider.id, models: picks } : { id: provider.id });
      draft = null;
      renderProviders();
      await movedSay(provider);
    } catch (failure) {
      error.textContent = moveWhy({ why: failure.why, error: failure.message }, provider);
      button.textContent = t("Try again");
      button.disabled = false;
      button.classList.remove("busy");
    }
  };
  box.append(button, error);
  return box;
};

window.movedSay = async function (provider) {
  const current = providers.providers.find((entry) => entry.id === provider.id);
  const accounts = current?.account?.logins?.length || 0;
  const models = (current?.models || []).filter((model) => model.on).length;
  saidMoved(t("{name} now runs on its plugin — {accounts}, {models}.", {
    name: provider.name,
    accounts: t(accounts === 1 ? "{n} account" : "{n} accounts", { n: accounts }),
    models: t(models === 1 ? "{n} model" : "{n} models", { n: models }),
  }));
  state = await api("state");
  renderAgents();
};
