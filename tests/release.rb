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
        abort "Missing release notes" unless args.include?("--generate-notes") &&
          args.each_cons(2).include?(["--notes-file", template])
      elsif ok || File.exist?("invoked")
        abort "Expected rejection for #{body.inspect}"
      end
    end
  end
end
