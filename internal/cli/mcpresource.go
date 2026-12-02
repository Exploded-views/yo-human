package cli

import (
	_ "embed" // the skill text is compiled in, so a client without a skill system still gets it

	"github.com/Exploded-views/yo-human/internal/mcpstdio"
)

// mcpSkillURI is where the "reaching your human" skill is served as an MCP resource.
const mcpSkillURI = "yo-human://skills/reaching-your-human"

// mcpSkillText is a byte-identical copy of skills/reaching-your-human/SKILL.md. A test keeps the
// two equal; go:embed cannot reach outside this package's directory, so the copy lives here.
//
//go:embed skilltext/reaching-your-human.md
var mcpSkillText string

// mcpResources are the resources the server offers: the one skill.
func mcpResources() []mcpstdio.Resource {
	return []mcpstdio.Resource{{
		URI:         mcpSkillURI,
		Name:        "reaching-your-human",
		Description: "How to reach your human with these tools: levels, dedup, exit 75, confirm.",
		MIMEType:    "text/markdown",
		Text:        mcpSkillText,
	}}
}
