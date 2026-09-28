package buildinfo

import "runtime/debug"

var Version = "dev"
var Commit = "unknown"
var BuiltAt = "unknown"

type Info struct {
	Version  string `json:"version"`
	Commit   string `json:"commit"`
	BuiltAt  string `json:"built_at"`
	Modified bool   `json:"modified"`
}

func Current() Info {
	i := Info{Version: Version, Commit: Commit, BuiltAt: BuiltAt}
	if build, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range build.Settings {
			switch setting.Key {
			case "vcs.revision":
				if i.Commit == "unknown" {
					i.Commit = setting.Value
				}
			case "vcs.modified":
				i.Modified = setting.Value == "true"
			}
		}
	}
	return i
}
