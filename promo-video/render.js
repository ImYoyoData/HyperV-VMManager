const { chromium } = require("playwright-core");
const fs = require("fs");
const path = require("path");
const { execFileSync } = require("child_process");

const ROOT = __dirname;
const FPS = 30;
const FRAMES = 3600;
const WORKERS = Math.max(1, Number(process.env.WORKERS || 2));
const OUT = path.join(ROOT, "frames", "final");
const CHROME = process.env.CHROME ||
  "C:/Program Files/Google/Chrome/Application/chrome.exe";

fs.mkdirSync(OUT, { recursive: true });

function framePath(i) {
  return path.join(OUT, `frame-${String(i).padStart(5, "0")}.jpg`);
}

(async () => {
  console.log(`rendering ${FRAMES} frames with ${WORKERS} worker(s) -> ${OUT}`);
  const browser = await chromium.launch({
    executablePath: CHROME,
    headless: true,
    args: [
      "--allow-file-access-from-files",
      "--disable-web-security",
      "--hide-scrollbars",
      "--force-device-scale-factor=1",
      "--disable-lcd-text",
    ],
  });
  const url = "file:///" + path.join(ROOT, "index.html").replace(/\\/g, "/");
  const pages = [];
  for (let w = 0; w < WORKERS; w++) {
    const page = await browser.newPage({
      viewport: { width: 1920, height: 1080 },
      deviceScaleFactor: 1,
    });
    await page.goto(url);
    await page.waitForFunction("window.PROMO_READY === true", { timeout: 30000 });
    pages.push(page);
  }

  const started = Date.now();
  let done = 0;
  async function worker(w) {
    const page = pages[w];
    for (let i = w; i < FRAMES; i += WORKERS) {
      const t = i / FPS;
      await page.evaluate((time) => window.renderAt(time), t);
      await page.screenshot({
        path: framePath(i),
        type: "jpeg",
        quality: 90,
        animations: "disabled",
      });
      done++;
      if (done % 120 === 0) {
        const elapsed = (Date.now() - started) / 1000;
        const rate = done / elapsed;
        const remain = (FRAMES - done) / rate;
        console.log(
          `  ${done}/${FRAMES}  ${elapsed.toFixed(0)}s  ` +
          `eta ${remain.toFixed(0)}s  (${rate.toFixed(1)} fps)`
        );
      }
    }
  }
  await Promise.all(pages.map((_, w) => worker(w)));
  await browser.close();
  console.log(`frames done in ${((Date.now() - started) / 1000).toFixed(1)}s`);

  // Poster from the opening lockup.
  fs.copyFileSync(framePath(60), path.join(ROOT, "poster.jpg"));

  // Contact sheet: one frame every 5 seconds, 5x5.
  execFileSync("ffmpeg", [
    "-y",
    "-i", path.join(OUT, "frame-%05d.jpg"),
    "-vf", "select='not(mod(n\\,150))',scale=480:-1,tile=5x5",
    "-frames:v", "1",
    path.join(ROOT, "contact-sheet.jpg"),
  ], { stdio: "inherit" });

  // Final encode.
  execFileSync("ffmpeg", [
    "-y",
    "-framerate", String(FPS),
    "-i", path.join(OUT, "frame-%05d.jpg"),
    "-i", path.join(ROOT, "audio", "final.m4a"),
    "-c:v", "libx264",
    "-preset", "medium",
    "-crf", "18",
    "-pix_fmt", "yuv420p",
    "-profile:v", "high",
    "-level", "4.1",
    "-c:a", "aac",
    "-b:a", "192k",
    "-shortest",
    "-movflags", "+faststart",
    path.join(ROOT, "promo.mp4"),
  ], { stdio: "inherit" });
  console.log("done -> promo.mp4");
})();
