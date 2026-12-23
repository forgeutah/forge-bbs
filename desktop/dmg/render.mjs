// Draws background.svg as the two pictures the disk image carries: one at
// the window's size and one at twice that, for sharp screens.
//   npm run dmg:background
// With "preview" it also writes preview.png (not kept in git): the same
// picture with the two icons roughly where Finder puts them, to judge the
// layout without building a disk image.
import { readFileSync, writeFileSync } from "node:fs";
import { Resvg } from "@resvg/resvg-js";

const here = new URL("./", import.meta.url);
const svg = readFileSync(new URL("background.svg", here), "utf8");

function draw(source, width) {
  return new Resvg(source, { fitTo: { mode: "width", value: width }, font: { loadSystemFonts: true } })
    .render()
    .asPng();
}

writeFileSync(new URL("background.png", here), draw(svg, 660));
writeFileSync(new URL("background@2x.png", here), draw(svg, 1320));

if (process.argv[2] === "preview") {
  const icon = readFileSync(new URL("../src-tauri/icons/128x128@2x.png", here)).toString("base64");
  const label = (x, text) =>
    `<text x="${x}" y="295" text-anchor="middle" font-family="Helvetica Neue, Helvetica" font-size="13" fill="#000">${text}</text>`;
  const icons = `
    <image x="106" y="141" width="128" height="128" href="data:image/png;base64,${icon}"/>
    <rect x="434" y="151" width="112" height="100" rx="12" fill="#3b9cf5"/>
    ${label(170, "Forge BBS")}${label(490, "Applications")}
  </svg>`;
  writeFileSync(new URL("preview.png", here), draw(svg.replace("</svg>", icons), 1320));
}
