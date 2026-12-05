{ pkgs, ... }:

{
  env = {
    CGO_ENABLED = "0";
    GOTOOLCHAIN = "auto";
  };

  languages.nix = {
    enable = true;
    lsp.enable = true;
  };

  packages = with pkgs; [
    curl
    delve
    gcc
    go
    gofumpt
    golangci-lint
    gopls
    gotools
    jq
    just
    nixfmt-tree
    yaml-language-server
  ];
}
