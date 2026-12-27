require "yaml"
require "tmpdir"

workflow = YAML.load_file(".github/workflows/release.yml")
steps = workflow.fetch("jobs").fetch("validate").fetch("steps")
check = steps.find { |step| step["name"] == "Require release commit on main" }.fetch("run")

Dir.mktmpdir do |dir|
  Dir.chdir(dir) do
    abort unless system("git", "init", "-q")
    def commit(message)
      abort unless system("git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                          "commit", "-qm", message, "--allow-empty")
    end
    commit("base")
    base = `git rev-parse HEAD`.strip
    commit("main")
    abort unless system("git", "update-ref", "refs/remotes/origin/main", "HEAD")
    abort "Rejected main" unless system("bash", "-ec", check)
    abort unless system("git", "checkout", "-q", "--detach", base)
    abort "Rejected earlier main commit" unless system("bash", "-ec", check)
    commit("side branch")
    abort "Accepted side branch" if system("bash", "-ec", check, out: File::NULL)
  end
end

publish = workflow.fetch("jobs").fetch("publish").fetch("steps")
                  .find { |step| step["name"] == "Publish GitHub Release" }.fetch("run")
template = ".github/release-notes.md"
notes = File.read(template)
stub = <<~'BASH'
  git() { :; }
  gh() { printf '%s\n' "$@" > invoked; }
BASH

Dir.mktmpdir do |dir|
  Dir.chdir(dir) do
    Dir.mkdir(".github")
    Dir.mkdir("dist")
    assets = %w[
      dist/awsctx_1.0.0_linux_amd64.tar.gz dist/awsctx_1.0.0_linux_arm64.tar.gz
      dist/awsctx_1.0.0_darwin_amd64.tar.gz dist/awsctx_1.0.0_darwin_arm64.tar.gz
      dist/awsctx_1.0.0_skills.tar.gz dist/checksums.txt
    ]
    assets.each { |path| File.write(path, "") }
    [nil, "", " \t\n", :unreadable, notes].each do |body|
      File.write(template, body) if body
      File.chmod(0, template) if body == :unreadable
      if body == :unreadable && File.readable?(template)
        File.chmod(0o600, template)
        next
      end
      ok = system("bash", "-ec", stub + publish, out: File::NULL, err: File::NULL)
      File.chmod(0o600, template) if body == :unreadable
      if body == notes
        abort "Expected release with template" unless ok && File.exist?("invoked")
        args = File.readlines("invoked", chomp: true)
        abort "Publish must include all attested files" unless args.grep(%r{^dist/}).sort == assets.sort
        abort "Missing release notes" unless args.include?("--generate-notes") &&
          args.each_cons(2).include?(["--notes-file", template])
      elsif ok || File.exist?("invoked")
        abort "Expected rejection for #{body.inspect}"
      end
    end
  end
end

jobs = workflow.fetch("jobs")
abort "Build must be read-only" unless
  jobs.fetch("build").fetch("permissions", workflow.fetch("permissions")) == {"contents" => "read"}
abort "Publish must wait for attestation" unless Array(jobs.dig("publish", "needs")).include?("attest")
abort "Publish requires only contents write" unless jobs.dig("publish", "permissions") == {"contents" => "write"}
attest = jobs.fetch("attest")
abort "Unexpected attestation permissions" unless attest.fetch("permissions") == {
  "contents" => "read", "id-token" => "write", "attestations" => "write"
}
provenance = attest.fetch("steps").find { |step| step["uses"].to_s.start_with?("actions/attest@") }
abort "Missing actions/attest" unless provenance
[attest, provenance].each do |item|
  abort "Attestation must be unconditional" if item.key?("if")
  abort "Attestation failures must block publishing" if item["continue-on-error"]
end
abort "Attestation must cover all release files" unless provenance.dig("with", "subject-path") == "dist/*"

%w[attest publish].each do |job|
  abort "#{job} must depend directly on build" unless Array(jobs.dig(job, "needs")).include?("build")
  download = jobs.fetch(job).fetch("steps").find { |step| step["uses"].to_s.start_with?("actions/download-artifact@") }
  abort "Wrong artifact for #{job}" unless download.dig("with", "artifact-ids") == '${{ needs.build.outputs.artifact-id }}'
end
expiration = YAML.load_file(".github/workflows/tap-token.yml").dig("jobs", "expiration")
abort "Tap token requires the homebrew environment" unless
  [jobs.fetch("homebrew"), expiration].all? { |job| job["environment"] == "homebrew" }
