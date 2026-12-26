require "yaml"

path = "skills/awsctx/SKILL.md"
start, header, body = File.read(path).split(/^---$/, 3)
abort "Invalid skill frontmatter" unless start == "" && header && body
metadata = YAML.safe_load(header)
abort "Skill name must match its directory" unless metadata["name"] == File.basename(File.dirname(path))
description = metadata["description"]
abort "Invalid skill description" unless description.is_a?(String) && description.strip.length.between?(1, 1024)
abort "Missing skill instructions" if body.strip.empty?
