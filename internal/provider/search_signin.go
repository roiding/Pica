package provider

// PluginAccountKey is the account's key in the plugin host's sign-ins
// (provider or provider#slot), "" for a provider not a plugin's.
func (p Provider) PluginAccountKey() string {
	if !p.IsPlugin() {
		return ""
	}
	return p.Account.pluginKey
}
