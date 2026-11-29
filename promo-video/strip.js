// Render a short window frame-by-frame and tile it into one contact strip,
// so motion / easing can be judged from a single image.
//   node strip.js <start> <end> <step> [out]
const { chromium } = require("playwright-core");
const path = require("path");
const fs = require("fs");
const { execFileSync } = require("child_process");

(async () => {
  const root = __dirname;
  const [start, end, step] = process.argv.slice(2).map(Number);
  const out = process.argv[5] || `strip-${start}-${end}.jpg`;
  const dir = path.join(root, "frames", "strip");
  fs.rmSync(dir, { recursive: true, force: true });
  fs.mkdirSync(dir, { recursive: true });

  const browser = await chromium.launch({
    executablePath: "C:/Program Files/Google/Chrome/Application/chrome.exe",
    headless: true,
    args: ["--allow-file-access-from-files", "--disable-web-security"],
  });
  const page = await browser.newPage({ viewport: { width: 1920, height: 1080 } });
  await page.goto("file:///" + path.join(root, "index.html").replace(/\\/g, "/"));
  await page.waitForFunction("window.PROMO_READY === true", { timeout: 30000 });

  let i = 0;
  for (let t = start; t <= end + 1e-6; t += step) {
    await page.evaluate((time) => window.renderAt(time), t);
    await page.screenshot({
      path: path.join(dir, `f-${String(i).padStart(3, "0")}.jpg`),
      type: "jpeg",
      quality: 88,
    });
    i++;
  }
  await browser.close();

  const cols = Math.min(i, 6);
  const rows = Math.ceil(i / cols);
  execFileSync("ffmpeg", [
    "-y",
    "-framerate", "1",
    "-i", path.join(dir, "f-%03d.jpg"),
    "-vf", `scale=420:-1,tile=${cols}x${rows}`,
    "-frames:v", "1",
    path.join(root, out),
  ], { stdio: "ignore" });
  console.log(`strip ${i} frames -> ${out}`);
})();
