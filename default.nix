{ buildGoModule, lib }:
let
  # Single source of truth. cmd/VERSION is also embedded in the binary, so a plain
  # `go build ./cmd` reports the same number, and the release workflow refuses a
  # tag that disagrees with it.
  version = lib.removeSuffix "\n" (builtins.readFile ./cmd/VERSION);
in
buildGoModule {
  pname = "agent-usage-check";
  inherit version;
  src = ./.;

  # Dependencies come from go.mod / go.sum (nothing is vendored).
  # After any dependency change, refresh the hash with:
  #   nix build .#default 2>&1 | grep 'got:'
  vendorHash = "sha256-g+yaVIx4jxpAQ/+WrGKxhVeliYx7nLQe/zsGpxV4Fn4=";

  subPackages = [ "cmd" ];
  ldflags = [ "-X main.version=${version}" ];

  # subPackages also narrows the test list, so the default checkPhase would only
  # run ./cmd. Test the whole module instead: the internal packages hold every
  # interesting invariant.
  checkPhase = ''
    runHook preCheck
    export GOFLAGS=''${GOFLAGS//-trimpath/}
    buildGoDir test ./...
    runHook postCheck
  '';
  postInstall = ''
    mv $out/bin/cmd $out/bin/agent-usage-check
  '';
}
