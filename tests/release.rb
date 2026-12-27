require "digest"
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

package = workflow.fetch("jobs").fetch("build").fetch("steps")
                  .find { |step| step["name"] == "Build and package" }.fetch("run")
scan = package[/^ +sbom=.*?^ +jq -e [^\n]+/m] or abort "Missing SBOM generation"
checksums = package[/^cd dist\n.+/m] or abort "Missing release checksums"
publish = workflow.fetch("jobs").fetch("publish").fetch("steps")
                  .find { |step| step["name"] == "Publish GitHub Release" }.fetch("run")
oses = package[/^for os in (.+); do$/, 1] or abort "Missing OS loop"
arches = package[/^ +for arch in (.+); do$/, 1] or abort "Missing architecture loop"
platforms = oses.split.product(arches.split).map { |os, arch| "#{os}_#{arch}" }.sort
abort "Unexpected release platforms: #{platforms.join(', ')}" unless
  platforms == %w[darwin_amd64 darwin_arm64 linux_amd64 linux_arm64]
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
    assets = platforms.flat_map do |platform|
      base = "dist/awsctx_1.0.0_#{platform}"
      ["#{base}.tar.gz", "#{base}.spdx.json"]
    end
    assets += %w[dist/awsctx_1.0.0_skills.tar.gz dist/checksums.txt]
    File.write("syft", <<~'BASH')
      #!/bin/bash
      [[ "$1" == scan && "$2" == file:./awsctx && "$3" == -o && "$4" == spdx-json=* ]] || exit 1
      printf '{"spdxVersion":"SPDX-2.3","packages":[{"name":"github.com/lnw9jv/awsctx"}],"platform":"%s"}\n' "$(cat awsctx)" > "${4#spdx-json=}"
    BASH
    File.chmod(0o700, "syft")
    assets.grep(/\.tar\.gz$/).each { |path| File.write(path, path) }
    platforms.each do |platform|
      base = "dist/awsctx_1.0.0_#{platform}"
      File.write("awsctx", platform)
      env = {"archive" => "#{base}.tar.gz", "check" => "."}
      abort "Failed to scan #{platform}" unless system(env, "bash", "-ec", scan, out: File::NULL)
      abort "Wrong SBOM for #{platform}" unless File.read("#{base}.spdx.json").include?(platform)
    end
    # macOS ships shasum without GNU sha256sum.
    fallback = 'command -v sha256sum >/dev/null || sha256sum() { shasum -a 256 "$@"; }'
    abort "Checksum generation failed" unless system("bash", "-ec", fallback + "\n" + checksums, out: File::NULL)
    manifest = "dist/checksums.txt"
    expected = (assets - [manifest]).map { |path| "#{Digest::SHA256.file(path)}  #{File.basename(path)}" }
    abort "Wrong release checksums" unless File.readlines(manifest, chomp: true).sort == expected.sort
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
signers = attest.fetch("steps").select { |step| step["uses"].to_s.start_with?("actions/attest@") }
provenance, sboms = signers.partition { |step| !step.fetch("with").key?("sbom-path") }
abort "Expected one provenance step" unless provenance.size == 1
[attest, *signers].each do |item|
  abort "Attestation must be unconditional" if item.key?("if")
  abort "Attestation failures must block publishing" if item["continue-on-error"]
end
abort "Attestation must cover all release files" unless provenance.first.dig("with", "subject-path") == "dist/*"

expected = platforms.map do |platform|
  base = 'dist/awsctx_${{ steps.release.outputs.version }}_' + platform
  ["#{base}.tar.gz", "#{base}.spdx.json"]
end
pairs = sboms.map { |step| step.fetch("with").values_at("subject-path", "sbom-path") }
abort "Expected one matching SBOM per binary archive" unless pairs.sort == expected.sort

%w[attest publish].each do |job|
  abort "#{job} must depend directly on build" unless Array(jobs.dig(job, "needs")).include?("build")
  download = jobs.fetch(job).fetch("steps").find { |step| step["uses"].to_s.start_with?("actions/download-artifact@") }
  abort "Wrong artifact for #{job}" unless download.dig("with", "artifact-ids") == '${{ needs.build.outputs.artifact-id }}'
end
expiration = YAML.load_file(".github/workflows/tap-token.yml").dig("jobs", "expiration")
abort "Tap token requires the homebrew environment" unless
  [jobs.fetch("homebrew"), expiration].all? { |job| job["environment"] == "homebrew" }
