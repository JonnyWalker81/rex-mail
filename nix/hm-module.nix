# Home Manager module. The config file holds no passwords, only where each one
# is kept, so it can live in the Nix store.
self:
{
  config,
  lib,
  pkgs,
  ...
}:
let
  cfg = config.programs.rex-mail;
  toml = pkgs.formats.toml { };
in
{
  options.programs.rex-mail = {
    enable = lib.mkEnableOption "rex-mail, an email client for Rex";

    package = lib.mkOption {
      type = lib.types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.default;
      defaultText = lib.literalExpression "rex-mail.packages.\${system}.default";
      description = "The rex-mail package.";
    };

    settings = lib.mkOption {
      type = toml.type;
      default = { };
      example = lib.literalExpression ''
        {
          account = [
            {
              name = "personal";
              provider = "gmail";
              email = "you@example.com";
              password.keychain = { service = "rex-mail"; account = "you@example.com"; };
            }
          ];
        }
      '';
      description = ''
        The content of rex-mail/config.toml, described in docs/config.md.
        `version` is filled in. When empty, no file is written.
      '';
    };
  };

  config = lib.mkIf cfg.enable {
    home.packages = [ cfg.package ];
    xdg.configFile."rex-mail/config.toml" = lib.mkIf (cfg.settings != { }) {
      source = toml.generate "rex-mail-config.toml" ({ version = 1; } // cfg.settings);
    };
  };
}
