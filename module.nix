# Home-manager module for agent-usage-check.
#
# The module owns the configuration file so the YAML describing providers,
# display and output lives in the same place as the rest of your dotfiles.
#
# `settings` is passed through to YAML unchanged: the Go binary validates the
# schema with KnownFields, so an unknown key fails at startup with a line number
# instead of being silently ignored. Duplicating the schema as typed options
# here would only add a second place to forget when the Go schema changes.
{ packageFn }:
{
  config,
  lib,
  pkgs,
  ...
}:

let
  cfg = config.programs.agent-usage-check;
  yamlFormat = pkgs.formats.yaml { };
  configPath = "agent-usage-check/config.yaml";
in
{
  options.programs.agent-usage-check = {
    enable = lib.mkEnableOption "agent-usage-check, a status bar tool for AI agent rate limits";

    package = lib.mkOption {
      type = lib.types.package;
      default = packageFn pkgs;
      defaultText = lib.literalExpression "agent-usage-check.packages.\${system}.default";
      description = "The agent-usage-check package to install.";
    };

    settings = lib.mkOption {
      type = yamlFormat.type;
      default = { };
      description = ''
        Contents of the agent-usage-check configuration file, written verbatim to
        $XDG_CONFIG_HOME/${configPath}.

        All keys are optional. Paths must be absolute; `~` is not expanded. The
        generated file lives in the Nix store and is therefore world-readable, so
        a credential written here is exposed to every local user: prefer
        `auth = "file:///run/secrets/..."` or the provider's environment variable.

        Provider run-time dependencies are not installed by this module. The `agy`
        provider executes a binary, so either put it on the session PATH with
        `home.packages` or give it an absolute `providers.agy.exec`.
      '';
      example = lib.literalExpression ''
        {
          default_provider = "opencode-go";
          format = "json";
          display.mode = "remaining";
          providers = {
            opencode-go = {
              # Empty means $OPENCODE_API_KEY.
              auth = "";
              icon = "";
            };
            agy = {
              icon = "";
              exec = "agy";
              # agy verifies on its own side and can be slow; this is the default.
              timeout = "2m";
            };
          };
        }
      '';
    };
  };

  config = lib.mkIf cfg.enable {
    home.packages = [ cfg.package ];

    xdg.configFile.${configPath} = lib.mkIf (cfg.settings != { }) {
      source = yamlFormat.generate "agent-usage-check-config.yaml" cfg.settings;
    };
  };
}
