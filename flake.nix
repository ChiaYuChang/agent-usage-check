{
  description = "A config-first CLI and status bar tool for checking AI agent rate limits";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs =
    {
      self,
      nixpkgs,
      flake-utils,
    }:
    flake-utils.lib.eachDefaultSystem (
      system:
      let
        pkgs = nixpkgs.legacyPackages.${system};
      in
      {
        packages = rec {
          default = agent-usage-check;
          agent-usage-check = pkgs.callPackage ./default.nix {
            buildGoModule = pkgs.buildGo127Module;
          };
        };

        devShells.default = pkgs.mkShell {
          buildInputs = [
            pkgs.go_1_27
            pkgs.gopls
          ];
        };
      }
    )
    // {
      # Consume the package through nixpkgs so `pkgs.agent-usage-check` works.
      overlays.default = final: _prev: {
        agent-usage-check = self.packages.${final.stdenv.hostPlatform.system}.default;
      };

      # The package is built by this flake's pinned nixpkgs, so the module works
      # with any home-manager nixpkgs, including ones older than Go 1.27.
      homeManagerModules = rec {
        default = agent-usage-check;
        agent-usage-check = import ./module.nix {
          packageFn = pkgs: self.packages.${pkgs.stdenv.hostPlatform.system}.default;
        };
      };

      homeManagerModule = self.homeManagerModules.default;
    };
}
