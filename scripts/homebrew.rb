# Render the tap formula from the published release manifest.
tag, manifest = ARGV
abort "Expected vMAJOR.MINOR.PATCH" unless tag&.match?(/\Av\d+\.\d+\.\d+\z/)
version = tag.delete_prefix("v")
lines = File.readlines(manifest, chomp: true)
blocks = { "macos" => "darwin", "linux" => "linux" }.map do |os, platform|
  builds = { "arm" => "arm64", "intel" => "amd64" }.map do |cpu, arch|
    archive = "awsctx_#{version}_#{platform}_#{arch}.tar.gz"
    hashes = lines.map { |line| line[/\A([0-9a-f]{64})  #{Regexp.escape(archive)}\z/, 1] }.compact
    abort "Expected one checksum for #{archive}" unless hashes.size == 1
    <<~RUBY
      on_#{cpu} do
        url "https://github.com/lnw9jv/awsctx/releases/download/#{tag}/#{archive}"
        sha256 "#{hashes.first}"
      end
    RUBY
  end
  "  on_#{os} do\n" + builds.map { |b| b.gsub(/^/, "    ") }.join("\n") + "  end\n"
end

puts <<~FORMULA
  class Awsctx < Formula
    desc "Switch AWS profiles and regions"
    homepage "https://github.com/lnw9jv/awsctx"
    version "#{version}"
    license "MIT"

  #{blocks.join("\n")}
    def install
      bin.install "awsctx"
      generate_completions_from_executable bin/"awsctx", "completion", shells: [:bash, :zsh, :fish]
    end

    def caveats
      <<~EOS
        Enable profile switching in your shell startup file:
          Bash: eval "$(awsctx shell-init bash)"
          Zsh:  eval "$(awsctx shell-init zsh)"
          Fish: awsctx shell-init fish | source
      EOS
    end

    test do
      assert_equal "awsctx version #{version}", shell_output("\#{bin}/awsctx --version").strip
    end
  end
FORMULA
