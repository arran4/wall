package skills

import _ "embed"

// WallSkillMD is the canonical, offline-installable agent skill.
//
//go:embed wall/SKILL.md
var WallSkillMD []byte
