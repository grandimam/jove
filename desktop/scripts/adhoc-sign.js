// electron-builder's afterPack hook. Without a Developer ID certificate,
// electron-builder skips signing, and the bundle keeps only the linker's
// signature on its main executable: a downloaded copy is then refused on
// Apple silicon as "damaged". Ad-hoc signing the whole bundle instead gets
// macOS's usual prompt for apps that aren't notarized (Privacy & Security
// → Open Anyway). With a certificate (CSC_LINK or CSC_NAME), electron-
// builder signs properly after this and the hook stays out of the way.
const { execFileSync } = require("node:child_process")
const path = require("node:path")

exports.default = async function adhocSign(context) {
  if (context.electronPlatformName !== "darwin" || process.env.CSC_LINK || process.env.CSC_NAME) return
  const app = path.join(context.appOutDir, `${context.packager.appInfo.productFilename}.app`)
  execFileSync("codesign", ["--force", "--deep", "--sign", "-", app], { stdio: "inherit" })
  execFileSync("codesign", ["--verify", "--deep", "--strict", app], { stdio: "inherit" })
}
