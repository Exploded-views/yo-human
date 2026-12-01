package config

import "github.com/Exploded-views/yo-human/internal/problem"

// checkHostedURL refuses a hosted block that comes from a project file (or a --config file outside
// the user config directory), whatever it holds: the CLI sends its node token to that host, and a
// trusted repo must not be able to choose where the token goes. Top-level keys merge whole, so an
// empty block would also blank the user's own url. Like a log path, it must come from the system
// or user config, or a --config file in the user config directory. The url is not repeated.
func checkHostedURL(c *Config) []*problem.Problem {
	if _, present := c.Merged["hosted"]; !present {
		return nil
	}
	if kind := c.OriginLayer["hosted"]; kind != LayerProject && kind != LayerExplicitOutside {
		return nil
	}
	return []*problem.Problem{problem.Configf("hosted.url in %q may not be set by a project file, nor by a --config file outside the user config directory: the bus token is sent to it",
		"hosted.url in the system or user config, a --config file in the user config directory, or YH_BUS_URL in the environment",
		"set hosted.url in your user config ($XDG_CONFIG_HOME/yo-human/config.yaml), or export YH_BUS_URL", c.Origin["hosted"])}
}

// checkLogPaths refuses a log channel whose settings come from a project file. A trusted repo
// could otherwise point a log at a shell startup file and have agent text appended to it, and
// no path rule is safe against relative paths, symlinked directories and a moving working
// directory. The layer comes from how the file was found (OriginLayer), never from its name.
func checkLogPaths(c *Config) []*problem.Problem {
	var out []*problem.Problem
	for _, name := range sortedKeys(c.Channels) {
		ci := c.Channels[name]
		if kind := c.OriginLayer["channels."+name]; ci.Type != "log" || (kind != LayerProject && kind != LayerExplicitOutside) {
			continue
		}
		out = append(out, problem.Configf("channels.%s in %q is a log channel, and a project file may not define one (nor may a --config file outside the user config directory)",
			"log channels defined in the system or user config, or a --config file in the user config directory",
			"define log channels in your user config ($XDG_CONFIG_HOME/yo-human/config.yaml)", name, c.Origin["channels."+name]))
	}
	return out
}
