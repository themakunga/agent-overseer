{
  description = "Terminal dashboard for AI coding agent usage";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";

  outputs = {
    self,
    nixpkgs,
  }: {
    packages =
      nixpkgs.lib.genAttrs [
        "aarch64-darwin"
        "aarch64-linux"
        "x86_64-linux"
      ] (system: let
        pkgs = nixpkgs.legacyPackages.${system};
        inherit (pkgs) lib;
        agent-overseer = pkgs.buildGo126Module {
          pname = "agent-overseer";
          version = self.shortRev or "dev";

          src = lib.fileset.toSource {
            root = ./.;
            fileset = lib.fileset.unions [./go.mod ./go.sum ./cmd ./internal];
          };
          vendorHash = "sha256-DD6/BrZjjEWb4dp1+JDgHd7LUtxmuL8iItR/1ZDqCIk=";
          subPackages = ["cmd/agent-overseer"];
          env.CGO_ENABLED = "0";

          ldflags = [
            "-s"
            "-w"
            "-X main.version=${self.shortRev or "dev"}"
            "-X main.commit=${self.rev or "none"}"
          ];

          meta = {
            description = "Terminal dashboard for AI coding agent usage";
            homepage = "https://github.com/themakunga/agent-overseer";
            license = lib.licenses.mit;
            mainProgram = "agent-overseer";
          };
        };
      in {
        inherit agent-overseer;
        default = agent-overseer;
      });
  };
}
