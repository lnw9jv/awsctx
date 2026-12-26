package main

import (
	_ "embed"

	"github.com/lnw9jv/awsctx/cmd"
)

//go:embed skills/awsctx/SKILL.md
var skill string

var version = "dev"

func main() {
	cmd.RegisterSkills(skill)
	cmd.Execute(version)
}
