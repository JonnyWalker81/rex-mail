# Evaluates the module against stand-ins for the two Home Manager options it
# sets, and has rex-mailctl read the file it generates.
{
  pkgs,
  module,
  package,
}:
let
  inherit (pkgs) lib;
  evaluated = lib.evalModules {
    specialArgs = { inherit pkgs; };
    modules = [
      module
      {
        options.home.packages = lib.mkOption { type = lib.types.listOf lib.types.package; };
        options.xdg.configFile = lib.mkOption {
          type = lib.types.attrsOf (lib.types.submodule { options.source = lib.mkOption { type = lib.types.path; }; });
        };
        config.programs.rex-mail = {
          enable = true;
          settings.account = [
            {
              name = "personal";
              provider = "gmail";
              email = "you@example.com";
              password.keychain = {
                service = "rex-mail";
                account = "you@example.com";
              };
              smtp = { };
              folders = {
                order = [
                  "INBOX"
                  "Sent"
                ];
                aliases.Sent = "[Gmail]/Sent Mail";
              };
            }
            {
              name = "work";
              email = "you@example.org";
              imap.host = "imap.example.org";
              imap.port = 993;
              password.command = [
                "pass"
                "show"
                "mail/work"
              ];
            }
          ];
        };
      }
    ];
  };
  file = evaluated.config.xdg.configFile."rex-mail/config.toml".source;
in
assert evaluated.config.home.packages == [ package ];
pkgs.runCommand "rex-mail-hm-module" { } ''
  ${package}/bin/rex-mailctl config validate --config ${file} | tee $out
  grep -q '2 enabled' $out
''
