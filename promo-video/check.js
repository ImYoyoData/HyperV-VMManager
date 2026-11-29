const { chromium } = require("playwright-core");
const path = require("path");

(async () => {
  const root = __dirname;
  const browser = await chromium.launch({
    executablePath: "C:/Program Files/Google/Chrome/Application/chrome.exe",
    headless: true,
    args: ["--allow-file-access-from-files", "--disable-web-security"],
  });
  const page = await browser.newPage({ viewport: { width: 1920, height: 1080 } });
  await page.goto("file:///" + path.join(root, "index.html").replace(/\\/g, "/"));
  await page.waitForFunction("window.PROMO_READY === true", { timeout: 30000 });

  const times = [2, 10, 22, 34, 47, 56, 66, 78, 90, 100, 108, 111.6, 112.4, 113.2, 114.5, 116, 118, 119.8];
  for (const t of times) {
    await page.evaluate((time) => window.renderAt(time), t);
    const info = await page.evaluate((time) => {
      const q = (s) => document.querySelector(s);
      const qa = (s) => [...document.querySelectorAll(s)];
      const rect = (el) => {
        if (!el) return null;
        const r = el.getBoundingClientRect();
        return { x: Math.round(r.x), y: Math.round(r.y), w: Math.round(r.width), h: Math.round(r.height), op: el.style.opacity };
      };
      const scene = q(`.scene[data-scene]`);
      return {
        time,
        active: qa(".scene").filter((e) => e.style.display === "block").map((e) => e.dataset.scene),
        openWordOps: qa("#openWordmark .ch").slice(0, 4).map((e) => e.style.opacity),
        dashStatus: q(".dash-status")?.textContent,
        dashVisible: qa("#dashWindow .assemble").map((e) => e.style.opacity),
        stats: qa(".stat-value[data-count]").map((e) => e.textContent),
        search: q("#vmSearchText")?.textContent,
        rows: qa("#vmRows .vm-row").map((e) => ({ n: e.dataset.name, op: e.style.opacity, tf: e.style.transform })),
        camera: q("#vmCamera")?.style.transform,
        cards: qa(".wizard-card").map((e) => ({ op: e.style.opacity, tf: e.style.transform, z: e.style.zIndex })),
        flips: qa(".flip-inner").map((e) => e.style.transform),
        flipOps: qa(".flip-card").map((e) => e.style.opacity),
        net: qa(".net-path").map((e) => e.style.strokeDashoffset),
        packets: qa(".net-packet").map((e) => ({ l: e.style.left, t: e.style.top, op: e.style.opacity })),
        taskBar: qa("#taskPanel [data-p]").map((e) => e.style.width),
        taskPanel: q("#taskPanel")?.style.opacity,
        srv: { cam: q("#serverCamera")?.style.transform, sw: q("#srvSwitch")?.className, cap: q("#capText")?.textContent, btn: q("#loginBtn")?.className, pop: q("#srvBrowserPop")?.style.opacity },
        quad: { t: q("#q1Text")?.textContent, p: q("#q2Pct")?.textContent, port: q("#q4Port")?.textContent },
        outro: { brand: q("#outroBrand")?.style.opacity, tiles: qa(".quad").map((e) => e.style.opacity), meta: q(".outro-meta")?.style.opacity, url: q(".outro-url")?.style.opacity },
      };
    }, t);
    console.log(JSON.stringify(info));
  }
  await browser.close();
})();
