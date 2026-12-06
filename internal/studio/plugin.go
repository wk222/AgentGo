package studio

import "agentgo/internal/plugin"

// Plugin is the studio as an AgentGo plugin: it contributes the studio_* workflow node types while it runs and
// withdraws them when it stops. It is the in-process half of the studio; the other half is cmd/studio-app, the
// standalone program with its own UI. Both are thin shells over the same package.
func Plugin(d Deps) plugin.Plugin {
	return plugin.Plugin{
		Name: "studio",
		Apply: func(c *plugin.Context) error {
			dispose, err := Register(d)
			if err != nil {
				return err
			}
			c.Contribute("workflow_node", "studio_*", dispose)
			return nil
		},
	}
}
