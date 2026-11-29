const { chromium } = require("playwright-core");
const path = require("path");

(async () => {
  const root = __dirname;
  const browser = await chromium.launch({
    executablePath: "C:/Program Files/Google/Chrome/Application/chrome.exe",
    headless: true,
    args: ["--allow-file-access-from-files", "--disable-web-security"],
  });
  const page = await browser.newPage({
    viewport: { width: 1920, height: 1080 },
    deviceScaleFactor: 1,
  });
  const url = "file:///" + path.join(root, "index.html").replace(/\\/g, "/");
  await page.goto(url);
  await page.waitForFunction("window.PROMO_READY === true", { timeout: 30000 });
  const times = process.argv.slice(2).map(Number);
  const list = times.length ? times : [2, 10, 22, 34, 47, 56, 66, 78, 90, 108, 116];
  for (const t of list) {
    await page.evaluate((time) => window.renderAt(time), t);
    await page.screenshot({
      path: path.join(root, "frames", `preview-${String(t).padStart(6, "0")}.jpg`),
      type: "jpeg",
      quality: 92,
    });
    console.log("shot", t);
  }
  await browser.close();
})();
