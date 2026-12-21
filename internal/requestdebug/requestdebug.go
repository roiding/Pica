// Package requestdebug owns local request capture for Settings MCP and the GUI.
package requestdebug

func Status() DebugStatus { return RequestDebugStatus() }

func Set(on bool) error { return RequestDebugSet(on) }

func Get(id string) (RequestDebugRecord, error) { return RequestDebugGet(id) }

func List() ([]RequestDebugRecord, error) { return RequestDebugList() }

func Export(id string) (string, error) { return RequestDebugExport(id) }
