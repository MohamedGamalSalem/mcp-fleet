// Maintainer-only refresh. Release and Go builds use the checked-in files.
// Run with Node, npm and tar. The package tarballs must match these digests.
const {execFileSync} = require("node:child_process");
const fs = require("node:fs");
const {createHash} = require("node:crypto");
const path = require("node:path");
const os = require("node:os");

const packages = [
  ["xterm", "6.0.0", "TQwDdQGtwwDt+2cgKDLn0IRaSxYu1tSUjgKarSDkUM0ZNiSRXFpjxEsvc/Zgc5kq5omJ+V0a8/kIM2WD3sMOYg=="],
  ["addon-fit", "0.11.0", "jYcgT6xtVYhnhgxh3QgYDnnNMYTcf8ElbxxFzX0IZo+vabQqSPAjC3c1wJrKB5E19VwQei89QCiZZP86DCPF7g=="]
];
const notices = ["MCP Fleet Dashboard terminal components", "https://github.com/xtermjs/xterm.js"];
const dest = path.resolve(__dirname, "../internal/relay/adminui/xterm");
const cwd = fs.mkdtempSync(path.join(os.tmpdir(), "fleet-vendor-"));
fs.mkdirSync(dest, {recursive: true});
try {
  for (const [name, version, hash] of packages) {
    const pkg = "@xterm/" + name + "@" + version;
    const args = ["pack", "--ignore-scripts", "--json", pkg];
    const [{filename}] = JSON.parse(execFileSync("npm", args, {cwd}));
    const data = fs.readFileSync(path.join(cwd, filename));
    if (createHash("sha512").update(data).digest("base64") !== hash) throw Error("Digest mismatch for " + pkg);
    const read = file => execFileSync("tar", ["-xOzf", filename, "package/" + file], {cwd, encoding: "utf8"});
    const terms = read("LICENSE").trimEnd();
    notices.push("", pkg, terms);
    const license = "/* " + pkg + "\n" + terms + "\n*/\n";
    let js = read("lib/" + name + ".mjs").replace(/\/\/# sourceMappingURL=.*$/m, "").trimEnd();
    if (name === "xterm") {
      // Give only xterm's own generated layout styles the page's CSP nonce.
      // No inline-style exception or global document monkey-patch is needed.
      let count = 0;
      js = js.replace(/(?:\w+\.)?(?:mainDocument|_document|document)\.createElement\("style"\)/g, match => {
        count++;
        return "Object.assign(" + match + ",{nonce:document.querySelector('script[nonce]').nonce})";
      });
      if (count !== 3) throw Error("Review upstream style handling before updating xterm");
      fs.writeFileSync(path.join(dest, "xterm.css"), read("css/xterm.css").trimEnd() + "\n");
    }
    fs.writeFileSync(path.join(dest, name + ".mjs"), license + js + "\n");
  }
  fs.writeFileSync(path.resolve(__dirname, "../THIRD_PARTY_NOTICES.txt"), notices.join("\n") + "\n");
} finally {
  fs.rmSync(cwd, {recursive:true, force:true});
}
