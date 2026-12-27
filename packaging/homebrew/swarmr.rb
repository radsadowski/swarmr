class Swarmr < Formula
  desc "Manage AI coding agent sessions in zellij tabs"
  homepage "https://github.com/radsadowski/swarmr"
  url "https://github.com/radsadowski/swarmr/archive/refs/tags/v@VERSION@.tar.gz"
  sha256 "@SHA256@"
  license "MIT"

  depends_on "go" => [:build, :test]

  def install
    system "go", "build", *std_go_args(ldflags: "-s -w -X swarmr/internal/cli.version=#{version}"), "."
  end

  def caveats
    <<~EOS
      swarmr needs zellij (0.45 or later) and git on PATH at runtime.
      The default agent is kimchi. Run `swarmr doctor` to verify your setup.
    EOS
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/swarmr --version")
    assert_match "Usage", shell_output("#{bin}/swarmr --help")
  end
end
