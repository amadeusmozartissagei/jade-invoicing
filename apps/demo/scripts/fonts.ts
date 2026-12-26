// Makes the font files in fonts/: the two typefaces, cut down to the
// characters the page can show. Run it after a text changes (npm run fonts);
// lib/text/glyphs.test.ts fails when a character is missing.
//
// The sources come from google/fonts at one commit and are checked against
// their digests. Both are under the SIL Open Font License (fonts/OFL-*.txt).
import { createHash } from "node:crypto"
import { mkdirSync, writeFileSync } from "node:fs"
import subsetFont from "subset-font"
import { characters } from "../lib/text/characters.ts"

const commit = "d50d12f162efc7bde4ce60f64b03949c56c9f317"
const fonts = [
  { out: "zen-kaku-500", path: "zenkakugothicnew/ZenKakuGothicNew-Medium.ttf", sha256: "651a3f7280b7f36262601ee76d8388a8dc4372dcc67aff025a608939a562b525" },
  { out: "zen-kaku-900", path: "zenkakugothicnew/ZenKakuGothicNew-Black.ttf", sha256: "795819a979184981842994d8f4eb9e14ce443d687bd5e731d6ca67ded8f92261" },
  { out: "mplus-code-500", path: "mplus1code/MPLUS1Code%5Bwght%5D.ttf", sha256: "ff68678c5bd7e9d9d6ab6d57e4355aabe30f6b8f8bff9bd59baf6a7807dcfd36", variationAxes: { wght: 500 } },
]

async function download(path: string): Promise<Buffer> {
  const response = await fetch(`https://raw.githubusercontent.com/google/fonts/${commit}/ofl/${path}`)
  if (!response.ok) throw new Error(`${path}: ${response.status}`)
  return Buffer.from(await response.arrayBuffer())
}

const dir = new URL("../fonts/", import.meta.url)
mkdirSync(dir, { recursive: true })
const text = characters()
await Promise.all([
  ...fonts.map(async ({ out, path, sha256, variationAxes }) => {
    const source = await download(path)
    if (createHash("sha256").update(source).digest("hex") !== sha256) throw new Error(`${path} does not match its digest`)
    const subset = await subsetFont(source, text, { targetFormat: "woff2", variationAxes })
    writeFileSync(new URL(`${out}.woff2`, dir), subset)
    console.log(`${out}: ${[...text].length} characters, ${(subset.length / 1000).toFixed(1)} kB`)
  }),
  ...["zenkakugothicnew", "mplus1code"].map(async (name) => writeFileSync(new URL(`OFL-${name}.txt`, dir), await download(`${name}/OFL.txt`))),
])
writeFileSync(new URL("characters.txt", dir), `${text}\n`)
