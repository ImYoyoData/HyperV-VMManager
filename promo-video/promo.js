/* Deterministic 2D/3D motion-graphics renderer for the promo.
   Every visual state is a pure function of t, so frames can be captured
   without real-time animation. */
(() => {
  const T = window.PROMO;
  const $ = (sel, root = document) => root.querySelector(sel);
  const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));
  const clamp = (x, a, b) => Math.min(b, Math.max(a, x));
  const clamp01 = (x) => clamp(x, 0, 1);
  const lerp = (a, b, t) => a + (b - a) * t;
  const easeOutCubic = (t) => 1 - Math.pow(1 - clamp01(t), 3);
  const easeInCubic = (t) => Math.pow(clamp01(t), 3);
  const easeInOutCubic = (t) => {
    t = clamp01(t);
    return t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2;
  };
  const easeOutExpo = (t) => (t >= 1 ? 1 : 1 - Math.pow(2, -10 * clamp01(t)));
  const easeOutBack = (t) => {
    const c1 = 1.70158;
    const c3 = c1 + 1;
    t = clamp01(t);
    return 1 + c3 * Math.pow(t - 1, 3) + c1 * Math.pow(t - 1, 2);
  };
  const pingPong = (t) => (t % 2 <= 1 ? t % 2 : 2 - (t % 2));

  const tf = (el, x = 0, y = 0, s = 1, r = 0, o = 1, blur = 0, rx = 0, ry = 0) => {
    if (!el) return;
    el.style.transform = `translate3d(${x}px,${y}px,0) scale(${s}) rotate(${r}deg) rotateX(${rx}deg) rotateY(${ry}deg)`;
    el.style.opacity = String(o);
    el.style.filter = blur > 0.05 ? `blur(${blur}px)` : "none";
  };

  const splitChars = (el) => {
    if (!el) return [];
    const text = el.dataset.text || el.textContent;
    el.dataset.text = text;
    el.innerHTML = "";
    const spans = [];
    for (const ch of Array.from(text)) {
      const span = document.createElement("span");
      span.className = "ch";
      span.textContent = ch === " " ? "\u00a0" : ch;
      el.appendChild(span);
      spans.push(span);
    }
    return spans;
  };

  const typeText = (el, text, p) => {
    if (!el) return;
    el.textContent = text.slice(0, Math.floor(clamp01(p) * text.length));
  };

  const setChars = (chars, p) => {
    const n = Math.floor(clamp01(p) * chars.length);
    chars.forEach((ch, i) => {
      ch.style.opacity = i < n ? "1" : "0";
    });
  };

  const scenes = {};
  const sceneList = $$(".scene");

  // ---------- cinematic camera ----------
  // 全片共用一台“相机”：Catmull-Rom 式样条保证速度连续，
  // 场景之间的切换不再黑场硬切，而是相机持续运动中完成交接。
  const CAM_KEYS = [
    { t: 0.0, x: 0, y: 0, s: 1.055, r: 0 },
    { t: 1.9, x: 10, y: -4, s: 1.04, r: 0.06 },
    { t: 3.6, x: 20, y: -8, s: 1.025, r: 0.1 },
    { t: 4.682, x: 24, y: -10, s: 1.02, r: 0.1 },
    { t: 8.0, x: 8, y: 3, s: 1.0, r: 0 },
    { t: 12.2, x: -16, y: -6, s: 0.985, r: -0.08 },
    { t: 16.771, x: -24, y: 5, s: 1.0, r: 0 },
    { t: 19.8, x: 10, y: -9, s: 1.045, r: 0.08 },
    { t: 23.6, x: 28, y: 7, s: 1.03, r: 0.05 },
    { t: 27.246, x: 33, y: 9, s: 1.025, r: 0 },
    { t: 30.8, x: 4, y: 0, s: 1.0, r: -0.05 },
    { t: 35.8, x: -11, y: -4, s: 1.02, r: 0.05 },
    { t: 40.403, x: -21, y: -7, s: 1.035, r: 0 },
    { t: 44.8, x: 6, y: 3, s: 1.012, r: 0.06 },
    { t: 49.4, x: 17, y: -3, s: 1.0, r: 0 },
    { t: 53.13, x: 11, y: 0, s: 1.012, r: -0.05 },
    { t: 56.9, x: -9, y: 5, s: 0.99, r: -0.09 },
    { t: 60.621, x: -21, y: 0, s: 0.985, r: 0 },
    { t: 64.8, x: 7, y: -7, s: 1.012, r: 0.06 },
    { t: 68.8, x: 21, y: 3, s: 1.03, r: 0.03 },
    { t: 72.501, x: 27, y: 5, s: 1.035, r: 0 },
    { t: 76.2, x: -15, y: -2, s: 1.01, r: -0.06 },
    { t: 79.6, x: -4, y: 3, s: 1.0, r: 0 },
    { t: 82.593, x: 0, y: 0, s: 1.0, r: 0 },
    { t: 89.8, x: -9, y: 5, s: 1.015, r: 0.05 },
    { t: 96.8, x: 11, y: -3, s: 1.02, r: 0.01 },
    { t: 101.8, x: 19, y: 5, s: 1.03, r: 0.05 },
    { t: 105.08, x: 13, y: 2, s: 1.02, r: 0 },
    { t: 108.9, x: -7, y: -3, s: 1.0, r: -0.04 },
    { t: 111.213, x: 0, y: 0, s: 1.0, r: 0 },
    { t: 115.0, x: 0, y: 0, s: 1.022, r: 0 },
    { t: 119.981, x: 0, y: -3, s: 1.055, r: 0 },
  ];

  // 第 09 场的内部巡览相机
  const SRV_CAM = [
    { t: 0, x: 500, y: 540, s: 1.27 },
    { t: 2.8, x: 640, y: 534, s: 1.3 },
    { t: 6.9, x: 1380, y: 540, s: 1.245 },
    { t: 9.8, x: 1530, y: 546, s: 1.268 },
    { t: 13.6, x: 2460, y: 540, s: 1.24 },
    { t: 16.8, x: 2620, y: 534, s: 1.262 },
    { t: 22.487, x: 2660, y: 540, s: 1.24 },
  ];

  function spline(t, keys, dim) {
    const n = keys.length;
    if (t <= keys[0].t) return keys[0][dim];
    if (t >= keys[n - 1].t) return keys[n - 1][dim];
    let i = 0;
    while (i < n - 2 && t > keys[i + 1].t) i++;
    const k0 = keys[Math.max(0, i - 1)];
    const k1 = keys[i];
    const k2 = keys[i + 1];
    const k3 = keys[Math.min(n - 1, i + 2)];
    const h = (k2.t - k1.t) || 1;
    const u = clamp01((t - k1.t) / h);
    const m1 = ((k2[dim] - k0[dim]) / ((k2.t - k0.t) || 1)) * h;
    const m2 = ((k3[dim] - k1[dim]) / ((k3.t - k1.t) || 1)) * h;
    const u2 = u * u;
    const u3 = u2 * u;
    return (
      (2 * u3 - 3 * u2 + 1) * k1[dim] +
      (u3 - 2 * u2 + u) * m1 +
      (-2 * u3 + 3 * u2) * k2[dim] +
      (u3 - u2) * m2
    );
  }

  const camAt = (t) => ({
    x: spline(t, CAM_KEYS, "x"),
    y: spline(t, CAM_KEYS, "y"),
    s: spline(t, CAM_KEYS, "s"),
    r: spline(t, CAM_KEYS, "r"),
  });

  // 每个场景边界上的交接方式：out 是上一场离开时的位移终点，
  // in 是下一场入场时的起点，blur 让运动方向在溶解里被读出来。
  const CUTS = {
    "4.682": { dur: 0.62, out: { x: 0, y: -70, s: 1.06, rx: 5 }, in: { x: 0, y: 54, s: 0.93, rx: -5 }, blur: 2.5 },
    "16.771": { dur: 0.46, out: { x: -400, y: 0, s: 1.02, ry: -10 }, in: { x: 380, y: 0, s: 1.01, ry: 10 }, blur: 4 },
    "27.246": { dur: 0.62, out: { x: -360, y: 0, s: 1.03, ry: -8 }, in: { x: 320, y: 0, s: 0.98, ry: 8 }, blur: 4 },
    "40.403": { dur: 0.6, out: { x: 0, y: -320, s: 1.02, rx: 7 }, in: { x: 0, y: 300, s: 0.98, rx: -7 }, blur: 4 },
    "53.13": { dur: 0.52, out: { x: -320, y: 0, s: 1.04, ry: -7 }, in: { x: 320, y: 0, s: 0.95, ry: 7 }, blur: 4 },
    "60.621": { dur: 0.62, out: { x: 0, y: 0, s: 0.9, rx: 4 }, in: { x: 0, y: 0, s: 1.1, rx: -4 }, blur: 3 },
    "72.501": { dur: 0.62, out: { x: -380, y: 0, s: 1.0, ry: -9 }, in: { x: 360, y: 0, s: 1.0, ry: 9 }, blur: 4 },
    "82.593": { dur: 0.64, out: { x: 0, y: 0, s: 1.12, rx: 5 }, in: { x: 0, y: 0, s: 0.9, rx: -5 }, blur: 3 },
    "105.08": { dur: 0.48, out: { x: -440, y: 0, s: 1.02, ry: -11 }, in: { x: 440, y: 0, s: 1.0, ry: 11 }, blur: 5 },
    "111.213": { dur: 0.78, out: { x: 0, y: 0, s: 1.0 }, in: { x: 0, y: 0, s: 1.0 }, blur: 0 },
  };
  const cutList = Object.keys(CUTS).map((k) => ({ t: Number(k), ...CUTS[k] }));
  const cutAt = (t) => cutList.find((c) => Math.abs(c.t - t) < 0.001) || null;

  const stageCamera = $("#stageCamera");
  const videoFade = $("#videoFade");
  const bgGrid = $("#bgGrid");
  const bgGlow1 = $("#bgGlow1");
  const bgGlow2 = $("#bgGlow2");

  // ---------- init opening ----------
  const openWord = splitChars($("#openWordmark"));
  const openSubText = $("#openSub")?.dataset.text || "云电脑 · AI Agent · 本机 Hyper-V";
  if ($("#openSub")) {
    $("#openSub").dataset.text = openSubText;
    $("#openSub").innerHTML = `<span id="openSubText"></span><span class="caret" id="openCaret"></span>`;
  }
  const openSubEl = $("#openSubText");
  const openCaret = $("#openCaret");
  const crossV = $("#crossV");
  const crossH = $("#crossH");
  const crossRing = $("#crossRing");
  const crossLens = {
    v: crossV ? crossV.getTotalLength() : 0,
    h: crossH ? crossH.getTotalLength() : 0,
    r: crossRing ? crossRing.getTotalLength() : 0,
  };
  if (crossV) { crossV.style.strokeDasharray = String(crossLens.v); crossV.style.strokeDashoffset = String(crossLens.v); }
  if (crossH) { crossH.style.strokeDasharray = String(crossLens.h); crossH.style.strokeDashoffset = String(crossLens.h); }
  if (crossRing) { crossRing.style.strokeDasharray = String(crossLens.r); crossRing.style.strokeDashoffset = String(crossLens.r); }

  // ---------- init problem ----------
  const termCmd = $("#termCmd");
  const termCmdText = "Get-VM | Format-Table";
  const problemL1 = splitChars($("#problemL1"));
  const problemL2 = splitChars($("#problemL2"));
  const errLines = $$("[data-err]");

  // ---------- init dashboard slots ----------
  function initDashboardSlots() {
    const win = $("#dashWindow");
    const bp = $("#dashBlueprint");
    if (!win || !bp) return;
    const wr = win.getBoundingClientRect();
    bp.innerHTML = "";
    $$(".assemble", win).forEach((el) => {
      const r = el.getBoundingClientRect();
      const slot = document.createElement("div");
      slot.className = "slot";
      slot.dataset.label = el.dataset.label || "";
      slot.style.left = `${r.left - wr.left}px`;
      slot.style.top = `${r.top - wr.top}px`;
      slot.style.width = `${r.width}px`;
      slot.style.height = `${r.height}px`;
      bp.appendChild(slot);
      el._slot = slot;
      el._slotTop = r.top - wr.top;
      el._slotH = r.height;
      el._dir = el.dataset.dir || "bottom";
    });
  }

  // ---------- init VM ----------
  const vmRows = $$("#vmRows .vm-row");
  const vmSearchText = $("#vmSearchText");
  const vmSearchPh = $("#vmSearchPh");
  const vmCamera = $("#vmCamera");
  const vmCursor = $("#vmCursor");
  const vmToast = $("#vmToast");
  const vmQueue = $("#vmQueue");
  const vmQueueBadge = $("#vmQueueBadge");
  const vmQueueCount = $("#vmQueueCount");
  let vmSearchCenter = { x: 960, y: 540 };
  let vmActionCenter = { x: 1500, y: 520 };
  function initVM() {
    const box = $("#vmSearchBox");
    if (box) {
      const r = box.getBoundingClientRect();
      vmSearchCenter = { x: r.left + r.width / 2, y: r.top + r.height / 2 };
    }
    const action = vmRows[0]?.querySelector("[data-action='power']");
    if (action) {
      const r = action.getBoundingClientRect();
      vmActionCenter = { x: r.left + r.width / 2, y: r.top + r.height / 2 };
    }
  }

  // ---------- init stack ----------
  const stackStage = $("#stackStage");
  const capRow = $("#capRow");
  const capNote = $("#capNote");
  const stackCards = [];
  function initStack() {
    if (!stackStage) return;
    const data = [
      { tag: "STEP 01", title: "基本信息", desc: "名称、代数与存储位置", hero: false },
      { tag: "STEP 02", title: "磁盘与镜像", desc: "空硬盘、差异盘、完整复制、ISO", hero: false },
      { tag: "STEP 03", title: "硬件配置", desc: "CPU、内存、动态内存", hero: false },
      { tag: "READY", title: "新建虚拟机", desc: "配置检查通过，提交任务", hero: true },
      { tag: "STEP 04", title: "网络与确认", desc: "交换机、带宽、检查点", hero: false },
      { tag: "SECURITY", title: "安全检查", desc: "TPM、安全启动、VBS", hero: false },
      { tag: "RESOURCE", title: "资源检查", desc: "CPU、内存、磁盘余量", hero: false },
    ];
    data.forEach((d, i) => {
      const card = document.createElement("div");
      card.className = `wizard-card${d.hero ? " hero" : ""}`;
      card.dataset.i = String(i);
      card.innerHTML = `
        <div class="wc-top"></div>
        ${d.hero ? `<div class="hero-ring" id="heroRing"><svg viewBox="0 0 300 400" preserveAspectRatio="none"><defs><linearGradient id="heroRingGrad" x1="0" y1="0" x2="1" y2="1"><stop offset="0%" stop-color="#ffd88f"/><stop offset="100%" stop-color="#ff9f68"/></linearGradient></defs><rect id="heroRingRect" x="3" y="3" width="294" height="394" rx="18" fill="none" stroke="url(#heroRingGrad)" stroke-width="3" stroke-dasharray="1400" stroke-dashoffset="1400"/></svg></div>` : ""}
        <div class="wc-body">
          <div class="wc-tag">${d.tag}</div>
          <div class="wc-icon"></div>
          <div class="wc-title">${d.title}</div>
          <div class="wc-desc">${d.desc}</div>
          ${d.hero ? `<div class="mini-bars">
            <div class="mini-bar"><span>CPU</span><div class="mb"><i style="width:25%"></i></div><span>4/16</span></div>
            <div class="mini-bar"><span>内存</span><div class="mb"><i style="width:12.5%"></i></div><span>8/64</span></div>
            <div class="mini-bar"><span>磁盘</span><div class="mb"><i style="width:23%"></i></div><span>120/512</span></div>
          </div>` : `<div class="wc-lines"><div class="wc-line"></div><div class="wc-line short"></div><div class="wc-line"></div></div>`}
          ${d.hero ? `<div class="wc-foot"><span>检查通过</span><span class="wc-check">✓</span></div>` : `<div class="wc-foot"><span>Hyper-V 向导</span><span class="wc-check"></span></div>`}
        </div>`;
      stackStage.appendChild(card);
      stackCards.push(card);
    });
    const caps = [
      { label: "TPM 2.0", ok: true },
      { label: "安全启动", ok: true },
      { label: "嵌套虚拟化", ok: true },
      { label: "SR-IOV", ok: false },
      { label: "动态内存", ok: true },
    ];
    caps.forEach((c) => {
      const chip = document.createElement("span");
      chip.className = `cap-chip${c.ok ? "" : " off"}`;
      chip.innerHTML = `<span class="ck">${c.ok ? "✓" : "!"}</span>${c.label}${c.ok ? "" : " · 自动隐藏"}`;
      capRow.appendChild(chip);
    });
  }

  // ---------- init flip cards ----------
  const flipRow = $("#flipRow");
  const flipNote = $("#flipNote");
  const flipCards = [];
  function initFlip() {
    if (!flipRow) return;
    const data = [
      { title: "TPM 2.0", desc: "虚拟受信任平台模块，给来宾系统提供硬件级密钥存储。", meta: "SECURITY / TPM", big: "支持", sub: "已启用 · 主机能力已确认", ok: true },
      { title: "安全启动", desc: "只允许签名的引导程序运行，防止启动链被篡改。", meta: "SECURITY / UEFI", big: "支持", sub: "Microsoft Windows 模板", ok: true },
      { title: "嵌套虚拟化", desc: "在虚拟机里继续运行 Hyper-V、WSL2、Docker 和 Sandbox。", meta: "CPU / VMX", big: "支持", sub: "已开启 · Hyper-V 可用", ok: true },
      { title: "SR-IOV", desc: "把物理网卡的虚拟功能直通给虚拟机，需要网卡支持。", meta: "NETWORK / VF", big: "未检测到", sub: "物理网卡不支持 · 已自动隐藏", ok: false },
    ];
    data.forEach((d, i) => {
      const card = document.createElement("div");
      card.className = "flip-card";
      card.dataset.i = String(i);
      card.innerHTML = `
        <div class="flip-inner">
          <div class="flip-face front">
            <div class="fi"></div>
            <div class="ft">${d.title}</div>
            <div class="fd">${d.desc}</div>
            <div class="fmeta">${d.meta}</div>
            <div class="sheen"></div>
          </div>
          <div class="flip-face back${d.ok ? "" : " warn"}">
            <div class="back-ring">${d.ok ? "✓" : "!"}</div>
            <div class="big">${d.big}</div>
            <div class="sub">${d.sub}</div>
            <div class="fmeta">HOST CAPABILITY</div>
            <div class="sheen"></div>
          </div>
        </div>`;
      flipRow.appendChild(card);
      flipCards.push(card);
    });
  }

  // ---------- init network ----------
  const netPath1 = $("#netPath1");
  const netPath2 = $("#netPath2");
  const netPath3 = $("#netPath3");
  const netPackets = [$("#netPacket1"), $("#netPacket2"), $("#netPacket3")];
  const netPaths = [netPath1, netPath2, netPath3];
  const netLens = netPaths.map((p) => (p ? p.getTotalLength() : 0));
  const netIp = $("#netVmIp");
  const netPortTarget = $("#netPortTarget");
  const netFlash = $("#netFlash");
  netPaths.forEach((p, i) => {
    if (!p) return;
    p.style.strokeDasharray = String(netLens[i]);
    p.style.strokeDashoffset = String(netLens[i]);
  });

  // ---------- init tasks ----------
  const timelineTrack = $("#timelineTrack");
  const taskPanel = $("#taskPanel");
  const milestones = $$(".milestone");
  const taskBars = $$("#taskPanel [data-p]");

  // ---------- init server ----------
  const serverCamera = $("#serverCamera");
  const srvSwitch = $("#srvSwitch");
  const srvPill = $("#srvPill");
  const srvAddress = $("#srvAddress");
  const srvBrowserPop = $("#srvBrowserPop");
  const capPiece = $("#capPiece");
  const capFill = $("#capFill");
  const capHandle = $("#capHandle");
  const capText = $("#capText");
  const loginBtn = $("#loginBtn");
  const loginBadge = $("#loginBadge");
  const serverCursor = $("#serverCursor");
  const serverRipple = $("#serverRipple");
  const frpSvg = $(".frp-board svg");
  const frpCircles = [];
  if (frpSvg) {
    const defs = document.createElementNS("http://www.w3.org/2000/svg", "defs");
    defs.innerHTML = `<filter id="frpGlow" x="-50%" y="-50%" width="200%" height="200%"><feGaussianBlur stdDeviation="2.5" result="b"/><feMerge><feMergeNode in="b"/><feMergeNode in="SourceGraphic"/></feMerge></filter>`;
    frpSvg.appendChild(defs);
    for (let i = 0; i < 3; i++) {
      const c = document.createElementNS("http://www.w3.org/2000/svg", "circle");
      c.setAttribute("r", "4");
      c.setAttribute("fill", "#9be3ff");
      c.setAttribute("filter", "url(#frpGlow)");
      c.style.opacity = "0";
      frpSvg.appendChild(c);
      frpCircles.push(c);
    }
  }
  const frpPaths = $$(".frp-board .frp-line");
  const frpLens = frpPaths.map((p) => p.getTotalLength());
  frpPaths.forEach((p, i) => {
    p.style.strokeDasharray = String(frpLens[i]);
    p.style.strokeDashoffset = String(frpLens[i]);
  });

  // ---------- init quad ----------
  const q1Text = $("#q1Text");
  const q2Bar = $("#q2Bar");
  const q2Pct = $("#q2Pct");
  const q3Switch = $("#q3Switch");
  const q4Port = $("#q4Port");
  const q1Rows = $$(".quad.q1 .q-row");
  const quadFlashes = $$(".quad-flash");
  const quadTiles = $$(".quad");

  // ---------- init outro ----------
  const outroBrand = $("#outroBrand");

  // ---------- init new shot layers ----------
  const openSpot = $("#openSpot");
  const spotPool = $(".spot-pool");
  const spotCone = $(".spot-cone");
  const spotRing = $("#spotRing");
  const spotRingRect = $("#spotRingRect");
  const inkWipe = $("#inkWipe");
  const inkRing = $("#inkRing");
  const bokeh = $("#bokeh");
  const bokehEls = $$("#bokeh i");
  const streakEls = $$("#streaks .streak");
  const gapHud = $("#gapHud");
  const gapNum = $("#gapNum");
  const gapTicks = $("#gapTicks");
  const gapNeedle = $("#gapNeedle");
  const gapMeasure = $("#gapMeasure");
  const gapLine = $("#gapLine");
  const gapPill = $("#gapPill");
  const heroSpot = $("#heroSpot");

  const BOKEH_ORBS = [
    { c: "rgba(47,111,237,.26)", s: 520, x: 180, y: 120, ax: 46, ay: 30, sp: 0.19 },
    { c: "rgba(124,92,240,.22)", s: 440, x: 1600, y: 170, ax: 36, ay: 42, sp: 0.23 },
    { c: "rgba(105,214,255,.24)", s: 360, x: 1350, y: 800, ax: 52, ay: 26, sp: 0.17 },
    { c: "rgba(255,159,104,.20)", s: 400, x: 380, y: 840, ax: 40, ay: 34, sp: 0.21 },
    { c: "rgba(18,160,106,.18)", s: 320, x: 780, y: 90, ax: 30, ay: 24, sp: 0.25 },
    { c: "rgba(240,194,107,.22)", s: 380, x: 1760, y: 640, ax: 34, ay: 30, sp: 0.15 },
  ];
  bokehEls.forEach((el, i) => {
    const o = BOKEH_ORBS[i];
    if (!o) return;
    el.style.width = `${o.s}px`;
    el.style.height = `${o.s}px`;
    el.style.background = `radial-gradient(closest-side, ${o.c}, transparent 72%)`;
    el.style.left = "0";
    el.style.top = "0";
  });

  if (gapTicks) {
    let html = "";
    for (let i = 0; i < 70; i++) {
      html += `<i class="${i % 10 === 0 ? "major" : ""}"></i>`;
    }
    gapTicks.innerHTML = html;
  }

  // ---------- scene renderers ----------
  const renderers = {
    "01-opening"(local) {
      const crossP = easeOutCubic(clamp01(local / 0.7));
      if (crossV) crossV.style.strokeDashoffset = String(crossLens.v * (1 - crossP));
      if (crossH) crossH.style.strokeDashoffset = String(crossLens.h * (1 - easeOutCubic(clamp01((local - 0.15) / 0.7))));
      if (crossRing) crossRing.style.strokeDashoffset = String(crossLens.r * (1 - easeOutCubic(clamp01((local - 0.3) / 0.9))));
      const crossFade = 1 - easeOutCubic(clamp01((local - 2.9) / 0.8));
      const crossWrap = $(".crosshair");
      if (crossWrap) crossWrap.style.opacity = String(crossFade);

      const logoP = easeOutBack(clamp01((local - 0.25) / 0.8));
      const logoWrap = $(".open-logo-wrap");
      tf(logoWrap, 0, (1 - logoP) * 18, 0.7 + 0.3 * logoP, 0, clamp01((local - 0.2) / 0.6), (1 - logoP) * 10);

      openWord.forEach((ch, i) => {
        const p = clamp01((local - (0.5 + i * 0.033)) / 0.42);
        const e = easeOutBack(p);
        ch.style.opacity = String(clamp01(p * 1.4));
        ch.style.transform = `translateY(${(1 - e) * 18}px) scale(${1.55 - 0.55 * e})`;
        ch.style.filter = p < 0.85 ? `blur(${(1 - p) * 7}px)` : "none";
      });

      const subP = clamp01((local - 1.35) / 1.25);
      typeText(openSubEl, openSubText, subP);
      if (openCaret) openCaret.style.opacity = String(subP > 0 && subP < 1 ? (Math.sin(local * 10) > 0 ? 1 : 0) : (subP >= 1 && local < 2.9 ? 0.7 : 0));

      const version = $(".open-version");
      if (version) version.style.opacity = String(easeOutCubic(clamp01((local - 2.0) / 0.6)));

      const holdP = easeInOutCubic(clamp01((local - 3.35) / 1.2));
      const lockup = $("#openLockup");
      tf(lockup, 0, -26 * holdP, 1 - 0.04 * holdP, 0, 1, 0);
      const halo = $("#openHalo");
      if (halo) {
        halo.style.transform = `translate(-50%,-50%) scale(${1 + 0.05 * Math.sin(local * 1.8)})`;
        halo.style.opacity = String(0.75 + 0.25 * Math.sin(local * 1.8));
      }

      // spotlight-hero-card：钨丝聚光 + 香槟色轮廓扫两圈
      const spotIn = easeOutCubic(clamp01((local - 0.12) / 0.7));
      const spotOut = 1 - easeOutCubic(clamp01((local - 4.15) / 0.45));
      const spotOp = spotIn * spotOut;
      if (spotPool) {
        spotPool.style.opacity = String(0.55 + 0.45 * spotOp);
        spotPool.style.transform = `scale(${(0.92 + 0.08 * spotIn) * (1 + 0.03 * Math.sin(local * 2.2))})`;
      }
      if (spotCone) {
        spotCone.style.opacity = String(0.75 * spotOp);
        spotCone.style.transform = `rotate(${Math.sin(local * 0.7) * 1.2}deg) scaleY(${0.96 + 0.04 * spotIn})`;
      }
      if (spotRing && spotRingRect) {
        const lap1 = clamp01((local - 1.05) / 0.8);
        const lap2 = clamp01((local - 1.95) / 0.95);
        const off = local > 1.95
          ? 680 * (1 - easeOutCubic(lap2))
          : 680 * (1 - easeOutCubic(lap1));
        spotRingRect.style.strokeDashoffset = String(off);
        spotRing.style.opacity = String(spotOp * (local > 1.95 ? 0.62 : 0.95));
      }
    },

    "02-problem"(local) {
      const enter = easeOutCubic(clamp01((local + 0.28) / 0.8));
      const push = easeInOutCubic(clamp01((local - 0.3) / 11.2));
      const term = $("#problemTerminal");
      tf(term, (1 - enter) * -90 - 14 * push, (1 - enter) * 14 - 8 * push, (0.97 + 0.03 * enter) * (1 + 0.035 * push), 0, enter, (1 - enter) * 6, 0, (1 - enter) * 9);
      const shake = local > 9.2 ? Math.sin((local - 9.2) * 38) * 2.5 * (1 - clamp01((local - 9.2) / 1.2)) : 0;
      if (term) term.style.marginLeft = `${shake}px`;

      typeText(termCmd, termCmdText, clamp01((local + 0.32) / 0.85));
      const caret = $("#termCaret");
      if (caret) caret.style.opacity = String(local < 1.3 ? (Math.sin(local * 9) > 0 ? 1 : 0) : 0);
      const termTable = $("#termTable");
      if (termTable) termTable.style.opacity = String(easeOutCubic(clamp01((local + 0.1) / 0.6)));

      errLines.forEach((line, i) => {
        const p = clamp01((local - (1.4 + i * 0.6)) / 0.35);
        tf(line, (1 - p) * 18, 0, 1, 0, p, 0);
        line.style.textShadow = p > 0.5 ? "0 0 12px rgba(214,75,75,.22)" : "none";
      });

      const notes = $$(".p-note");
      notes.forEach((n, i) => {
        const p = easeOutBack(clamp01((local - (2.5 + i * 0.6)) / 0.7));
        tf(n, (1 - p) * 40 + 9 * push, (1 - p) * 16 + Math.sin(local * 1.1 + i) * 3 - 6 * push, (0.9 + 0.1 * p) * (1 + 0.05 * push), (1 - p) * (i % 2 ? -4 : 4), clamp01(p * 1.5), 0);
      });

      setChars(problemL1, clamp01((local - 2.5) / 0.9));
      setChars(problemL2, clamp01((local - 3.4) / 0.9));
      const stmt = $(".problem-statement");
      if (stmt) stmt.style.opacity = "1";
      const halo = $(".problem-halo");
      if (halo) halo.style.opacity = String(0.4 + 0.6 * clamp01(local / 4));
    },

    "03-dashboard"(local) {
      const win = $("#dashWindow");
      const enter = easeOutCubic(clamp01((local + 0.3) / 0.85));
      const push = easeInOutCubic(clamp01((local - 0.5) / 9.7));
      // graze-face-tour：大倾角贴面掠过，随后落回正视
      const glide = 1 - easeOutCubic(clamp01((local + 0.32) / 1.45));
      if (win) win.style.backgroundColor = `rgba(255,255,255,${(0.3 + 0.7 * enter).toFixed(2)})`;
      tf(
        win,
        -16 * push - 46 * glide,
        (1 - enter) * 18 + 9 * push + 12 * glide,
        (0.965 + 0.035 * enter) * (1 + 0.03 * push) * (1 - 0.055 * glide),
        0,
        enter,
        (1 - enter) * 5 + 1.6 * glide,
        18 * glide,
        -11 * glide
      );

      const scanStart = -0.45;
      const scanDur = 6.0;
      const scanP = easeInOutCubic(clamp01((local - scanStart) / scanDur));
      const scanY = lerp(-24, 930, scanP);
      const scanline = $("#dashScanline");
      if (scanline) {
        scanline.style.top = `${scanY}px`;
        scanline.style.opacity = String(local < scanStart + scanDur + 0.5 ? 1 : 0);
      }
      const components = $$(".assemble", win);
      const lands = [-0.1, 0.12, 0.3, 0.48, 0.66, 0.84, 1.02, 1.24, 1.46, 1.68];
      let landed = 0;
      components.forEach((el, idx) => {
        const land = lands[idx] ?? (1.68 + idx * 0.2);
        const p = clamp01((local - (land - 0.42)) / 0.52);
        if (p >= 1) landed++;
        const slot = el._slot;
        if (slot) slot.style.opacity = String(1 - p);
        const dir = el._dir;
        const offX = dir === "left" ? -520 : dir === "right" ? 520 : 0;
        const offY = dir === "top" ? -220 : dir === "bottom" ? 280 : 0;
        const e = easeOutBack(p);
        tf(el, offX * (1 - e), offY * (1 - e), 0.97 + 0.03 * e, dir === "left" || dir === "right" ? (1 - e) * 3 : 0, p, (1 - p) * 8);
      });
      const status = $("#dashStatus");
      if (status) {
        const total = components.length;
        status.textContent = local > 2.05 ? `✓ BUILT · ${landed}/${total}` : `BLUEPRINT · ${landed}/${total}`;
        status.style.color = local > 2.05 ? "#0b8a58" : "#2f6fed";
      }
      const countP = easeOutCubic(clamp01((local - 0.4) / 1.5));
      $$(".stat-value[data-count]").forEach((el) => {
        const target = Number(el.dataset.count || 0);
        const suffix = el.dataset.suffix || "";
        el.textContent = `${Math.round(target * countP)}${suffix}`;
      });
      if (win) win.style.boxShadow = local > 8.6
        ? `0 30px 80px rgba(33,54,96,.16), 0 0 ${40 + 30 * Math.sin(local * 2)}px rgba(79,140,255,.14)`
        : "0 30px 80px rgba(33,54,96,.16)";
    },

    "04-vm-list"(local) {
      const win = $(".vm-window");
      const enter = easeOutCubic(clamp01((local + 0.3) / 0.75));
      if (win) win.style.opacity = String(enter);

      const typeP = clamp01((local - 0.7) / 1.35);
      typeText(vmSearchText, "win11", typeP);
      if (vmSearchPh) vmSearchPh.style.opacity = String(typeP > 0.02 ? 0 : 1);

      const filterP = clamp01((local - 2.15) / 0.45);
      vmRows.forEach((row) => {
        const match = row.dataset.name.toLowerCase().startsWith("win11");
        row.style.display = "";
        if (match) {
          tf(row, 0, 0, 1, 0, 1);
        } else {
          tf(row, 0, 0, 1, 0, 1 - 0.78 * filterP);
        }
      });

      const zoomP = easeInOutCubic(clamp01((local - 0.45) / 1.15));
      const backP = easeInOutCubic(clamp01((local - 5.6) / 1.1));
      const zoom2P = easeInOutCubic(clamp01((local - 6.4) / 4.4));
      const punch = 0.022 * Math.exp(-Math.pow((local - 4.12) / 0.16, 2));
      const zoom = (1 + 0.16 * zoomP * (1 - backP)) * (1 + 0.05 * zoom2P) * (1 + punch);
      const tx = (960 - vmSearchCenter.x) * (zoom - 1) * (1 - backP) + (960 - vmActionCenter.x) * 0.05 * zoom2P;
      const ty = (540 - vmSearchCenter.y) * (zoom - 1) * (1 - backP) + (540 - vmActionCenter.y) * 0.05 * zoom2P;
      if (vmCamera) vmCamera.style.transform = `translate(${tx}px,${ty}px) scale(${zoom})`;

      const cursorIn = easeOutCubic(clamp01((local - 2.4) / 0.6));
      const cursorOut = 1 - easeOutCubic(clamp01((local - 5.2) / 0.5));
      const cMove = easeInOutCubic(clamp01((local - 2.7) / 1.1));
      const cx = lerp(1460, vmActionCenter.x, cMove);
      const cy = lerp(700, vmActionCenter.y, cMove);
      if (vmCursor) {
        vmCursor.style.left = `${cx - 12}px`;
        vmCursor.style.top = `${cy - 12}px`;
        vmCursor.style.opacity = String(cursorIn * cursorOut);
        vmCursor.style.transform = `scale(${0.9 + 0.1 * cursorIn})`;
      }
      const clicked = local > 4.05;
      const actionBtn = vmRows[0]?.querySelector("[data-action='power']");
      if (clicked && actionBtn) {
        actionBtn.textContent = "启动";
        const state = vmRows[0]?.querySelector(".tag");
        if (state) {
          state.className = "tag gray";
          state.textContent = "已关机";
        }
      }
      if (vmToast) vmToast.style.opacity = String(clamp01((local - 4.25) / 0.35) * (1 - clamp01((local - 8.5) / 0.5)));
      if (vmQueue) {
        vmQueue.style.opacity = String(clamp01((local - 4.7) / 0.45) * (1 - clamp01((local - 10.2) / 0.5)));
        vmQueue.style.transform = `translateY(${(1 - easeOutCubic(clamp01((local - 4.7) / 0.45))) * 12}px)`;
      }
      if (vmQueueBadge) vmQueueBadge.textContent = clicked ? "3" : "2";
      if (vmQueueCount) vmQueueCount.textContent = clicked ? "3" : "2";
      const q1 = $(".q-item .progress > i");
      if (q1) q1.style.width = `${lerp(64, 100, clamp01((local - 6.4) / 1.4))}%`;
    },

    "05-create-clone"(local) {
      // autolayout-gap-dial：间距参数驱动整排卡片，数字与几何同源同帧
      let gap;
      if (local < 4.35) gap = 138;
      else if (local < 4.85) gap = lerp(138, 92, easeInOutCubic((local - 4.35) / 0.5));
      else if (local < 6.0) gap = lerp(92, 208, easeInOutCubic((local - 4.85) / 1.15));
      else if (local < 6.55) gap = 208;
      else {
        const s = clamp01((local - 6.55) / 1.0);
        const damp = Math.exp(-4.5 * s) * Math.cos(9 * s);
        gap = 148 + (208 - 148) * damp;
      }
      const gapVal = Math.round(12 + (gap - 92) * (104 - 12) / (208 - 92));
      const fan = easeInOutCubic(clamp01((local - 4.55) / 0.55));
      const moveBlur =
        2.0 * Math.sin(Math.PI * clamp01((local - 4.85) / 1.15)) +
        1.4 * Math.sin(Math.PI * clamp01((local - 6.55) / 1.0));

      stackCards.forEach((card, i) => {
        const start = -0.45 + i * 0.26;
        const p = clamp01((local - start) / 0.85);
        const e = easeOutBack(p);
        const entryY = lerp(820, 0, e);
        const stackX = (i - 3) * 11;
        const stackY = -Math.abs(i - 3) * 3;
        const stackR = (i - 3) * 3.2;
        const k = i - 3;
        const fanX = k * gap;
        const fanR = k * 6.5;
        const x = lerp(stackX, fanX, fan);
        const y = entryY + lerp(stackY, -Math.abs(k) * 10, fan);
        const r = lerp(stackR, fanR, fan);
        const pull = i === 3 ? easeOutBack(clamp01((local - 7.85) / 0.85)) : 0;
        const dim = i === 3 ? 1 : 1 - 0.3 * easeOutCubic(clamp01((local - 7.85) / 0.7));
        tf(card, x, y - 52 * pull, 0.96 + 0.04 * e + 0.085 * pull, r, clamp01(p * 1.3) * dim, (1 - p) * 6 + moveBlur * (1 - pull));
        card.style.zIndex = String(i === 3 ? 30 : 10 + i);
        if (i === 3) {
          card.style.boxShadow = `0 34px 80px rgba(40, 60, 100, .22), 0 0 ${20 + 34 * pull}px rgba(255, 184, 92, ${0.22 + 0.3 * pull})`;
        }
      });

      // HUD 与测量线
      const hudIn = easeOutCubic(clamp01((local - 4.15) / 0.35)) * (1 - easeOutCubic(clamp01((local - 7.35) / 0.4)));
      if (gapHud) {
        gapHud.style.opacity = String(hudIn);
        gapHud.style.transform = `translateY(${(1 - hudIn) * 10}px)`;
      }
      if (gapNum) gapNum.textContent = String(gapVal);
      if (gapNeedle) gapNeedle.style.left = `${clamp01(gapVal / 120) * 100}%`;
      if (gapTicks) gapTicks.style.transform = `translateX(${(215 - gapVal * 2.05).toFixed(2)}px)`;
      if (gapMeasure) {
        const mOp = hudIn * fan;
        gapMeasure.style.opacity = String(clamp01(mOp));
        gapMeasure.style.transform = `translate(${(960 - gap).toFixed(2)}px, 706px)`;
      }
      if (gapLine) gapLine.style.width = `${Math.max(0, gap)}px`;
      if (gapPill) gapPill.textContent = `${gapVal} px`;

      // spotlight-hero-card：主角卡被一束暖光点亮，轮廓扫两圈
      const spotIn = easeOutCubic(clamp01((local - 7.45) / 0.6));
      const spotOut = 1 - easeOutCubic(clamp01((local - 10.6) / 0.6));
      if (heroSpot) {
        heroSpot.style.opacity = String(spotIn * spotOut);
        heroSpot.style.transform = `scale(${(0.94 + 0.06 * spotIn) * (1 + 0.02 * Math.sin(local * 2.1))})`;
      }
      const heroRingEl = $("#heroRing");
      const heroRingRectEl = $("#heroRingRect");
      if (heroRingEl && heroRingRectEl) {
        const lap1 = clamp01((local - 8.05) / 0.8);
        const lap2 = clamp01((local - 8.95) / 0.9);
        const off = local > 8.95
          ? 1400 * (1 - easeOutCubic(lap2))
          : 1400 * (1 - easeOutCubic(lap1));
        heroRingRectEl.style.strokeDashoffset = String(off);
        heroRingEl.style.opacity = String(spotIn * spotOut * (local > 8.95 ? 0.6 : 0.95));
      }

      const chips = $$(".cap-chip");
      chips.forEach((chip, i) => {
        const p = easeOutBack(clamp01((local - (8.85 + i * 0.15)) / 0.5));
        tf(chip, 0, (1 - p) * 12, 0.9 + 0.1 * p, 0, clamp01(p * 1.3), 0);
      });
      if (capNote) capNote.style.opacity = String(easeOutCubic(clamp01((local - 10.2) / 0.6)));
      const push = easeInOutCubic(clamp01((local - 0.35) / 11.6));
      if (stackStage) {
        stackStage.style.transform = `translate(${(-8 * push).toFixed(2)}px,${(6 * push).toFixed(2)}px) scale(${(1 + 0.035 * push).toFixed(4)})`;
      }
      if (capNote) capNote.style.transform = `translateY(${(-8 * push).toFixed(2)}px)`;
    },

    "06-capability-flip"(local) {
      flipCards.forEach((card, i) => {
        const enter = easeOutCubic(clamp01((local + 0.34 - i * 0.06) / 0.4));
        tf(card, 0, (1 - enter) * 24, 0.95 + 0.05 * enter, 0, enter, 0);
        const p = clamp01((local - (0.7 + i * 0.7)) / 1.1);
        const rot = 180 * easeOutBack(p);
        const inner = card.querySelector(".flip-inner");
        if (inner) inner.style.transform = `rotateY(${rot}deg)`;
        const sheen = card.querySelector(".front .sheen");
        if (sheen) {
          sheen.style.opacity = String(p > 0 && p < 0.8 ? 0.9 : 0);
          sheen.style.transform = `translateX(${lerp(-80, 340, p)}px) skewX(-14deg)`;
        }
      });
      if (flipNote) flipNote.style.opacity = String(easeOutCubic(clamp01((local - 4.5) / 0.7)));
      const push = easeInOutCubic(clamp01((local - 0.2) / 7.0));
      if (flipRow) flipRow.style.transform = `translate(${(6 * push).toFixed(2)}px,${(-4 * push).toFixed(2)}px) scale(${(1 + 0.03 * push).toFixed(4)})`;
    },

    "07-network"(local) {
      const draw = easeInOutCubic(clamp01((local - 0.5) / 1.7));
      netPaths.forEach((p, i) => {
        if (p) p.style.strokeDashoffset = String(netLens[i] * (1 - draw));
      });
      netPackets.forEach((packet, i) => {
        if (!packet || !netPaths[i]) return;
        const speed = 0.22 + i * 0.03;
        const prog = ((local * speed + i * 0.28) % 1 + 1) % 1;
        const pt = netPaths[i].getPointAtLength(prog * netLens[i]);
        packet.style.left = `${pt.x - 4}px`;
        packet.style.top = `${pt.y - 4}px`;
        packet.style.opacity = String(clamp01(local - 1.2) * 0.9);
      });
      const boxes = [".host-box", ".vm-box.v1", ".vm-box.v2", ".vm-box.v3"];
      boxes.forEach((sel, i) => {
        const el = $(sel);
        const p = easeOutCubic(clamp01((local + 0.3 - i * 0.1) / 0.75));
        tf(el, (1 - p) * (sel === ".host-box" ? -30 : 30), (1 - p) * 12, 0.97 + 0.03 * p, 0, p, 0);
      });
      const portPanel = $(".port-panel");
      const pp = easeOutCubic(clamp01((local - 2.7) / 0.55));
      tf(portPanel, 0, (1 - pp) * 18, 1, 0, pp, 0);
      const nat = $(".nat-pill");
      if (nat) nat.style.opacity = String(easeOutCubic(clamp01((local - 1.9) / 0.5)));

      const change = clamp01((local - 5.9) / 0.5);
      if (netIp) netIp.textContent = change > 0.5 ? "192.168.100.13" : "192.168.100.12";
      if (netPortTarget) netPortTarget.textContent = change > 0.5 ? "Ubuntu-Dev · 22（IP 已更新）" : "Ubuntu-Dev · 22";
      if (netFlash) netFlash.style.opacity = String(Math.sin(Math.PI * clamp01((local - 5.9) / 0.7)) * 0.5);
      if (netPath2) netPath2.style.strokeWidth = change > 0 ? "3.2" : "2.2";

      const ba = $("#netBefore");
      if (ba) ba.style.opacity = String(easeOutCubic(clamp01((local - 7.4) / 0.6)));
      const push = easeInOutCubic(clamp01((local - 0.3) / 11.2));
      const netCanvas = $(".net-canvas");
      if (netCanvas) {
        netCanvas.style.transform = `translate(${(8 * push + 4 * Math.sin(local * 0.35)).toFixed(2)}px,${(-6 * push).toFixed(2)}px) scale(${(1 + 0.028 * push).toFixed(4)})`;
      }
    },

    "08-tasks"(local) {
      const track = timelineTrack;
      if (track) {
        const pan = easeInOutCubic(clamp01((local - 0.2) / 4.0));
        track.style.transform = `translate(${-120 * pan}px,${-5 * pan}px)`;
        track.style.opacity = String(1 - clamp01((local - 4.4) / 0.6));
      }
      milestones.forEach((ms, i) => {
        const card = ms.querySelector(".ms-card");
        const dot = ms.querySelector(".ms-dot");
        const p = easeOutBack(clamp01((local + 0.35 - i * 0.62) / 0.72));
        if (card) {
          card.style.opacity = String(clamp01(p * 1.3));
          card.style.transform = `translateY(${(1 - p) * 26}px) scale(${0.95 + 0.05 * p})`;
        }
        if (dot) dot.style.transform = `scale(${0.5 + 0.5 * p})`;
      });
      const tp = easeOutCubic(clamp01((local - 4.5) / 0.6));
      const push = easeInOutCubic(clamp01((local - 5.2) / 4.3));
      if (taskPanel) {
        taskPanel.style.opacity = String(tp);
        taskPanel.style.transform = `translateY(${(1 - tp) * 18}px) scale(${(1 + 0.03 * push).toFixed(4)})`;
      }
      taskBars.forEach((bar, i) => {
        const target = Number(bar.dataset.p || 0);
        const p = clamp01((local - (4.9 + i * 0.25)) / 1.5);
        bar.style.width = `${target * p}%`;
      });
      const fail = clamp01((local - 6.6) / 0.6);
      const failRow = $(".task-fail");
      if (failRow) {
        failRow.style.background = `rgba(214,75,75,${0.04 + 0.04 * fail})`;
        failRow.style.boxShadow = `inset 0 0 0 ${1 + 1 * fail}px rgba(214,75,75,${0.14 + 0.18 * fail})`;
      }
    },

    "09-server-web"(local) {
      const centers = [480, 1500, 2520];
      const camX = spline(local, SRV_CAM, "x");
      const camS = spline(local, SRV_CAM, "s");
      const camY = 540 + 6 * Math.sin(local * 0.45);
      if (serverCamera) {
        serverCamera.style.transform =
          `translate(${(960 - camX * camS).toFixed(2)}px,${(540 - camY * camS + 10 * Math.sin(local * 0.33)).toFixed(2)}px) ` +
          `scale(${camS.toFixed(4)})`;
      }
      [$(".beat1"), $(".beat2"), $(".beat3")].forEach((beat, i) => {
        const k = clamp01(1 - Math.abs(camX - centers[i]) / 760);
        if (beat) beat.style.opacity = String(0.12 + 0.88 * k * k);
      });

      const on = local > 1.75;
      if (srvSwitch) srvSwitch.classList.toggle("on", on);
      if (srvPill) {
        srvPill.classList.toggle("off", !on);
        const dot = srvPill.querySelector(".dot");
        if (dot) dot.style.background = on ? "#12a06a" : "#a3aec0";
        srvPill.lastChild.textContent = on ? "服务端 17890" : "启动服务端";
      }
      if (srvAddress) srvAddress.textContent = on ? "http://127.0.0.1:17890" : "未启动";
      const srvStatus = $("#srvStatus");
      if (srvStatus) {
        srvStatus.textContent = on ? "运行中" : "已停止";
        srvStatus.className = on ? "tag green" : "tag gray";
      }
      if (srvBrowserPop) {
        const pop = easeOutBack(clamp01((local - 2.8) / 0.65));
        tf(srvBrowserPop, 0, (1 - pop) * 24, 0.9 + 0.1 * pop, 0, clamp01(pop * 1.2), 0);
      }

      const capP = easeInOutCubic(clamp01((local - 8.1) / 1.5));
      if (capPiece) capPiece.style.transform = `translateX(${520 * capP}px)`;
      if (capFill) capFill.style.width = `${520 * capP}px`;
      if (capHandle) capHandle.style.left = `${520 * capP}px`;
      if (capText) {
        capText.textContent = capP > 0.97 ? "验证通过" : "向右拖动滑块拼合图片";
        capText.style.color = capP > 0.97 ? "#0b8a58" : "";
      }
      if (loginBtn) loginBtn.classList.toggle("ready", capP > 0.97);
      if (loginBadge) loginBadge.style.opacity = String(clamp01((local - 9.9) / 0.4));
      if (loginBtn && local > 11.0) loginBtn.textContent = "已验证 · 进入控制台";

      const frpP = easeInOutCubic(clamp01((local - 14.6) / 1.5));
      frpPaths.forEach((p, i) => { p.style.strokeDashoffset = String(frpLens[i] * (1 - frpP)); });
      frpCircles.forEach((c, i) => {
        if (!frpPaths[i]) return;
        const prog = ((local * 0.28 + i * 0.31) % 1 + 1) % 1;
        const pt = frpPaths[i].getPointAtLength(prog * frpLens[i]);
        c.setAttribute("cx", String(pt.x));
        c.setAttribute("cy", String(pt.y));
        c.style.opacity = String(frpP);
      });

      // cursor + ripple
      let target = null;
      if (local < 6.2) target = { x: 1380, y: 180, at: 1.8 };
      else if (local < 13.2) target = { x: 500, y: 300, at: 9.6 };
      else target = { x: 960, y: 240, at: 15.0 };
      if (target) {
        const arrive = easeInOutCubic(clamp01((local - (target.at - 0.7)) / 0.7));
        const out = 1 - clamp01((local - (target.at + 0.35)) / 0.3);
        if (serverCursor) {
          serverCursor.style.left = `${lerp(target.x + 160, target.x, arrive) - 12}px`;
          serverCursor.style.top = `${lerp(target.y + 80, target.y, arrive) - 12}px`;
          serverCursor.style.opacity = String(clamp01(arrive * 1.5) * out);
        }
        const rp = clamp01((local - target.at) / 0.45);
        if (serverRipple) {
          serverRipple.style.left = `${target.x - 11}px`;
          serverRipple.style.top = `${target.y - 11}px`;
          serverRipple.style.transform = `scale(${0.4 + rp * 2.2})`;
          serverRipple.style.opacity = String(rp > 0 && rp < 1 ? 1 - rp : 0);
        }
      }
    },

    "10-rhythm"(local, t) {
      const typeP = clamp01((local - 0.35) / 1.0);
      typeText(q1Text, "ubuntu", typeP);
      const filter = clamp01((local - 1.45) / 0.35);
      q1Rows.forEach((row, i) => {
        if (i === 0) tf(row, 0, 0, 1, 0, 1);
        else tf(row, 0, 0, 1, 0, 1 - 0.82 * filter);
      });
      const q2p = easeOutCubic(clamp01((local - 0.9) / 2.3));
      if (q2Bar) q2Bar.style.width = `${Math.round(q2p * 100)}%`;
      if (q2Pct) q2Pct.textContent = `${Math.round(q2p * 100)}%`;
      const q3on = local > 1.7;
      if (q3Switch) q3Switch.classList.toggle("on", q3on);
      const q4p = easeOutCubic(clamp01((local - 1.8) / 1.2));
      if (q4Port) q4Port.textContent = String(Math.round(lerp(20000, 20363, q4p)));
      quadFlashes.forEach((flash, i) => {
        const times = [1.4, 3.1, 1.7, 2.8];
        const p = clamp01((local - times[i]) / 0.3);
        flash.style.opacity = String(p > 0 && p < 1 ? Math.sin(p * Math.PI) * 0.16 : 0);
      });

      // beat-step-list-theme-cycle：四宫格按拍换色
      const BEAT_COLORS = ["#2f6fed", "#12a06a", "#c08417", "#6b4fd8"];
      const BEAT_RGBA = ["rgba(47,111,237,.07)", "rgba(18,160,106,.07)", "rgba(192,132,23,.08)", "rgba(107,79,216,.07)"];
      const beatT = local - 0.55;
      const beatIdx = beatT > 0 ? Math.floor(beatT / 0.5) % 4 : -1;
      quadTiles.forEach((q, i) => {
        const active = i === beatIdx;
        q.style.borderColor = active ? BEAT_COLORS[i] : "#e1e8f4";
        q.style.boxShadow = active
          ? `inset 0 0 0 999px ${BEAT_RGBA[i]}, inset 0 0 0 2px ${BEAT_COLORS[i]}, 0 22px 60px rgba(47, 111, 237, .12)`
          : "none";
        const label = q.querySelector(".q-label");
        if (label) label.style.color = active ? BEAT_COLORS[i] : "";
      });

      // 收尾减法：四宫格按 01→04 依次向外蒸发，黑场交给字标
      const outroStart = T.scenes.find((s) => s.id === "11-outro").start;
      const ol = t - outroStart;
      const dirs = [[-170, -30], [0, -130], [0, 150], [170, 30]];
      quadTiles.forEach((q, i) => {
        const p = easeInCubic(clamp01((ol - (0.35 + i * 0.12)) / 0.55));
        const [dx, dy] = dirs[i];
        q.style.transform = `translate(${dx * p}px, ${dy * p}px) scale(${1 - 0.05 * p})`;
        q.style.opacity = String(1 - p);
        q.style.filter = p > 0.02 ? `blur(${p * 7}px)` : "none";
      });

      const grid = $(".quad-grid");
      if (grid) {
        const gp = easeInOutCubic(clamp01((local - 0.15) / 5.6));
        grid.style.transform = `translate(${(-10 * gp).toFixed(2)}px,${(5 * gp).toFixed(2)}px) scale(${(1 + 0.026 * gp).toFixed(4)}) rotate(${(0.18 * gp).toFixed(3)}deg)`;
      }
    },

    "11-outro"(local) {
      const brandP = easeOutCubic(clamp01((local - 1.9) / 0.8));
      const holdPush = easeInOutCubic(clamp01((local - 3.4) / 5.3));
      if (outroBrand) {
        outroBrand.style.opacity = String(brandP);
        outroBrand.style.transform =
          `translateY(${((1 - brandP) * 20 - 8 * holdPush).toFixed(2)}px) ` +
          `scale(${((0.9 + 0.1 * brandP) * (1 + 0.025 * holdPush)).toFixed(4)})`;
      }
      const meta = $(".outro-meta");
      const url = $(".outro-url");
      if (meta) meta.style.opacity = String(easeOutCubic(clamp01((local - 4.9) / 0.6)));
      if (url) {
        url.style.opacity = String(easeOutCubic(clamp01((local - 6.5) / 0.7)));
        url.style.transform = `translateY(${(1 - easeOutCubic(clamp01((local - 6.5) / 0.7))) * 10}px)`;
      }
    },
  };

  function renderAt(t) {
    // 相机：样条路径 + 极轻微的持续呼吸，保证画面任何时刻都在运动
    const cam = camAt(t);
    const bx = 5 * Math.sin(t * 0.27 + 0.7);
    const by = 4 * Math.sin(t * 0.23 + 1.9);
    const bs = 1 + 0.0035 * Math.sin(t * 0.19 + 0.4);
    if (stageCamera) {
      stageCamera.style.transform =
        `translate3d(${(cam.x + bx).toFixed(2)}px,${(cam.y + by).toFixed(2)}px,0) ` +
        `scale(${(cam.s * bs).toFixed(4)}) rotate(${(cam.r + 0.05 * Math.sin(t * 0.21)).toFixed(3)}deg)`;
    }
    if (bgGrid) {
      bgGrid.style.transform =
        `translate(${(-cam.x * 0.4 - bx * 0.6).toFixed(2)}px,${(-cam.y * 0.4 - by * 0.6).toFixed(2)}px) ` +
        `scale(${(1 + (cam.s - 1) * 0.6).toFixed(4)})`;
    }
    if (bgGlow1) bgGlow1.style.transform = `translate(${(-cam.x * 0.5 - bx).toFixed(2)}px,${(-cam.y * 0.5 - by).toFixed(2)}px)`;
    if (bgGlow2) bgGlow2.style.transform = `translate(${(-cam.x * 0.3 - bx * 0.8).toFixed(2)}px,${(-cam.y * 0.3 - by * 0.8).toFixed(2)}px)`;

    // 光斑：产品段落里的柔和光点
    if (bokeh) {
      const bIn = clamp01(Math.min((t - 17.2) / 2.4, (109.6 - t) / 2.4));
      bokeh.style.opacity = String(0.72 * bIn);
    }
    bokehEls.forEach((el, i) => {
      const o = BOKEH_ORBS[i];
      if (!o) return;
      const x = o.x + Math.sin(t * o.sp + i * 1.7) * o.ax;
      const y = o.y + Math.cos(t * o.sp * 1.27 + i) * o.ay;
      el.style.transform = `translate(${x.toFixed(1)}px,${y.toFixed(1)}px)`;
    });

    // 飞线：场景切换时横掠的光线
    if (streakEls.length) {
      const cuts = [27.246, 53.13, 72.501, 105.08];
      let p = -1;
      for (const c of cuts) {
        const q = (t - (c - 0.06)) / 0.52;
        if (q > 0 && q < 1) { p = q; break; }
      }
      streakEls.forEach((line, i) => {
        const pi = p - i * 0.05;
        if (pi <= 0 || pi >= 1) { line.style.opacity = "0"; return; }
        const e = easeOutCubic(pi);
        const y = 170 + i * 330;
        const x0 = -520 + e * 2800;
        line.setAttribute("y1", String(y));
        line.setAttribute("y2", String(y + (i % 2 ? 48 : -34)));
        line.setAttribute("x1", String(x0));
        line.setAttribute("x2", String(x0 + 760));
        line.style.opacity = String(Math.sin(Math.PI * pi) * 0.55);
      });
    }

    // 印刷质感转场：60.621 处用纸墨洇开吃掉旧景
    if (inkWipe && inkRing) {
      const inkT0 = 60.42;
      const inkT1 = 61.35;
      if (t > inkT0 && t < inkT1) {
        const p = clamp01((t - inkT0) / (inkT1 - inkT0));
        const r = 90 + 1760 * Math.pow(p, 1.7) * (1 + 0.03 * Math.sin(p * 21));
        document.documentElement.style.setProperty("--ink-r", `${r.toFixed(1)}px`);
        inkWipe.style.opacity = "1";
        inkRing.style.opacity = String(0.9 * Math.sin(Math.PI * Math.min(1, p * 1.05)));
      } else {
        inkWipe.style.opacity = "0";
        inkRing.style.opacity = "0";
      }
    }

    for (const el of sceneList) {
      const id = el.dataset.scene;
      const s = T.scenes.find((x) => x.id === id);
      if (!s) continue;
      const local = t - s.start;
      const isRhythm = id === "10-rhythm";
      const enterCut = cutAt(s.start);
      const exitCut = isRhythm ? null : cutAt(s.end);
      const inHalf = enterCut ? enterCut.dur * 0.5 : 0;
      const outHalf = exitCut ? exitCut.dur * 0.5 : 0;
      const visible = isRhythm
        ? local >= -inHalf - 0.05
        : local >= -inHalf - 0.05 && local <= s.duration + outHalf + 0.05;
      el.style.display = visible ? "block" : "none";
      if (!visible) continue;

      let tx = 0;
      let ty = 0;
      let sc = 1;
      let rot = 0;
      let rx = 0;
      let ry = 0;
      let alpha = 1;
      let blur = 0;

      if (enterCut) {
        const u = clamp01((local + inHalf) / enterCut.dur);
        const e = easeOutCubic(u);
        const inA = clamp01(u / 0.34);
        tx = enterCut.in.x * (1 - e);
        ty = enterCut.in.y * (1 - e);
        sc = lerp(enterCut.in.s, 1, e);
        rx = (enterCut.in.rx || 0) * (1 - e);
        ry = (enterCut.in.ry || 0) * (1 - e);
        alpha = inA * inA * (3 - 2 * inA);
        blur = enterCut.blur * Math.sin(Math.PI * u);
      }
      if (exitCut) {
        const u = clamp01((local - (s.duration - outHalf)) / exitCut.dur);
        const e = easeInCubic(u);
        const outA = clamp01((u - 0.62) / 0.38);
        tx += exitCut.out.x * e;
        ty += exitCut.out.y * e;
        sc *= lerp(1, exitCut.out.s, e);
        rot = (exitCut.out.r || 0) * e;
        rx += (exitCut.out.rx || 0) * e;
        ry += (exitCut.out.ry || 0) * e;
        alpha *= 1 - outA * outA * (3 - 2 * outA);
        blur += exitCut.blur * Math.sin(Math.PI * u) * (1 - 0.5 * u);
      }

      if (isRhythm) {
        el.style.transform =
          `translate3d(${tx.toFixed(2)}px,${ty.toFixed(2)}px,0) ` +
          `scale(${sc.toFixed(4)}) rotateX(${rx.toFixed(3)}deg) rotateY(${ry.toFixed(3)}deg)`;
        el.style.opacity = String(clamp01(alpha));
        el.style.filter = blur > 0.05 ? `blur(${blur.toFixed(2)}px)` : "none";
      } else {
        el.style.transform =
          `translate3d(${tx.toFixed(2)}px,${ty.toFixed(2)}px,0) ` +
          `scale(${sc.toFixed(4)}) rotate(${rot.toFixed(3)}deg) ` +
          `rotateX(${rx.toFixed(3)}deg) rotateY(${ry.toFixed(3)}deg)`;
        el.style.opacity = String(clamp01(alpha));
        el.style.filter = blur > 0.05 ? `blur(${blur.toFixed(2)}px)` : "none";
      }
      renderers[id]?.(local, t);
    }

    if (videoFade) {
      let op = 0;
      if (t < 0.55) op = 1 - easeOutCubic(t / 0.55);
      if (t > 118.9) op = Math.max(op, easeInOutCubic((t - 118.9) / Math.max(0.2, T.duration - 118.9)));
      videoFade.style.opacity = String(clamp01(op));
    }
  }

  function init() {
    initDashboardSlots();
    initVM();
    initStack();
    initFlip();
    renderAt(0);
    window.PROMO_READY = true;
  }

  window.renderAt = renderAt;
  window.PROMO_DURATION = T.duration;
  window.PROMO_FPS = T.fps;

  document.fonts.ready.then(() => {
    requestAnimationFrame(() => {
      requestAnimationFrame(init);
    });
  });

  // Optional live preview: index.html?play=1
  if (new URLSearchParams(location.search).get("play") === "1") {
    let start = performance.now();
    const loop = (now) => {
      const t = ((now - start) / 1000) % T.duration;
      renderAt(t);
      requestAnimationFrame(loop);
    };
    document.fonts.ready.then(() => requestAnimationFrame(loop));
  } else {
    const q = new URLSearchParams(location.search).get("t");
    if (q !== null) {
      document.fonts.ready.then(() => requestAnimationFrame(() => renderAt(Number(q))));
    }
  }
})();
