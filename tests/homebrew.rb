require "open3"
require "tempfile"

Tempfile.create("checksums") do |file|
  archives = %w[darwin linux].product(%w[amd64 arm64]).map.with_index do |(os, arch), i|
    ["awsctx_1.2.3_#{os}_#{arch}.tar.gz", i.to_s * 64]
  end
  command = [RbConfig.ruby, "scripts/homebrew.rb", "v1.2.3", file.path]
  archives.reverse_each { |name, hash| file.puts "#{hash}  #{name}" }
  archives.each { |name, _| file.puts "#{'a' * 64}  #{name.sub('.tar.gz', '.spdx.json')}" }
  file.flush
  formula, status = Open3.capture2(*command)
  abort "Formula generation failed" unless status.success?
  abort "Formula should derive version from its URL" if formula.match?(/^    version /)
  abort "Formula should use default completion shells" if formula.include?("shells:")
  archives.each do |name, hash|
    abort "Wrong checksum for #{name}" unless formula.include?(%Q(/v1.2.3/#{name}"\n      sha256 "#{hash}"))
  end
  file.truncate(0)
  abort "Accepted missing checksums" if system(*command, err: File::NULL)
end
