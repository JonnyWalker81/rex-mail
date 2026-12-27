{
  description = "rex-mail, an email client for Rex built as a block plugin";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";

  outputs =
    { self, nixpkgs }:
    let
      forAllSystems =
        f:
        nixpkgs.lib.genAttrs [
          "aarch64-darwin"
          "x86_64-linux"
          "aarch64-linux"
        ] (system: f nixpkgs.legacyPackages.${system});
    in
    {
      # The rex executable is not here on purpose. It comes from the machine,
      # because the plugin has to match the Rex that loads it.
      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShell {
          packages = [
            pkgs.go
            pkgs.gopls
            pkgs.gnumake
            pkgs.git
            pkgs.jq
            pkgs.gitleaks
          ];
        };
      });

      packages = forAllSystems (pkgs: {
        default = pkgs.buildGoModule {
          pname = "rex-mail";
          version = "0.1.0";
          src = self;
          vendorHash = "sha256-HK77IqtcQK7tjBse1SqYL5c8vDSHJY5D5uasXE++CD4=";
          subPackages = [
            "cmd/rex-mail"
            "cmd/rex-mailctl"
          ];
          env.CGO_ENABLED = 0;
          # The Lua module that goes next to Rex's init.lua, and the sample
          # config file.
          postInstall = ''
            install -Dm644 lua/rexmail.lua $out/share/rex-mail/rexmail.lua
            install -Dm644 examples/config.toml $out/share/rex-mail/config.toml
          '';
          meta.mainProgram = "rex-mail";
          meta.license = pkgs.lib.licenses.mit;
        };
      });

      homeManagerModules.default = import ./nix/hm-module.nix self;

      checks = forAllSystems (pkgs: {
        hm-module = import ./nix/hm-module-check.nix {
          inherit pkgs;
          module = self.homeManagerModules.default;
          package = self.packages.${pkgs.stdenv.hostPlatform.system}.default;
        };
      });
    };
}
