require "yaml"
require "open3"

# Exercise the workflow without a real token or API request. Requires GNU date.
workflow = YAML.load_file(".github/workflows/tap-token.yml")
check = workflow.fetch("jobs").fetch("expiration").fetch("steps").first.fetch("run")
stub = <<~'BASH'
  gh() { printf 'HTTP/2 200\r\n%s\r\n' "$HEADER"; }
BASH

[30, 14, 1, -1, nil].each do |days|
  header = days ? "GitHub-Authentication-Token-Expiration: #{(Time.now + days * 86400).utc}" : ""
  output, status = Open3.capture2e({"HEADER" => header}, "bash", "-ec", stub + check)
  expected = days.nil? ? "Cannot verify" : days > 14 ? "Token expires" : "Rotate"
  abort "Unexpected result for #{days.inspect} days: #{output}" unless
    status.success? == (days.to_i > 14) && output.include?(expected)
end
