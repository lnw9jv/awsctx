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
