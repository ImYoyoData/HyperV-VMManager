# Hyper-V 虚拟机管理助手 · 两分钟宣传片

这是为当前项目制作的 2 分钟产品宣传片工程。视频为 **1920×1080 / 30fps / 119.98 秒**，包含中文 TTS 旁白、
产品界面动效、字幕式信息层级和背景 BGM。

最终文件：

- `promo.mp4` — 成片
- `poster.jpg` — 封面
- `contact-sheet.jpg` — 分镜缩略图
- `shot-map.json` — 每个镜头的时间、类别、提示词文件和用途

## 镜头来源与覆盖

镜头语言取自 [video-shotcraft](https://vincentwei1021.github.io/video-shotcraft/)（仓库
[Vincentwei1021/video-shotcraft](https://github.com/Vincentwei1021/video-shotcraft)）。
`prompts/` 下保留了实际使用的镜头提示词原文；`shot-map.json` 记录了每个镜头在片中的时间。

10 个类别各至少使用一次：

| category | shot | time | usage in this video |
| --- | --- | --- | --- |
| opening | `brand-ink-open` | 00:00 | 十字准星、字标压印、副标打字机；相机缓慢收拢 |
| typography | `typewriter-moves` | 00:04 | PowerShell 表格、端口冲突、任务超时逐行出现，相机持续推近终端 |
| effects | `scanline-assemble-flyin` | 00:16 | 扫描线装配侧栏、统计卡、主机信息和 VM 表格，窗口带轻微 3D 俯仰 |
| interaction | `type-and-filter` | 00:27 | 搜索 win11、表格收敛、光标点击电源操作，相机两次推近（搜索框、操作行） |
| ui-entrance | `card-stack` | 00:40 | 七张向导卡弹入、叠摞、展开、抽出主卡，整组卡片缓慢推近 |
| transition | `card-flip-reveal` | 00:53 | 能力卡 3D 翻面，支持/不支持直接给出结论，卡片组带透视推近 |
| effects | `glow-flyline-moves` | 01:00 | 宿主机与虚拟机之间的发光连线和数据包，画布整体呼吸式缩放 |
| data | `timeline-travel` | 01:12 | v0.3 → v0.5 → v0.6 时间轴横移，随后推近任务队列和完整日志 |
| camera | `cursor-flyover` | 01:22 | 服务端开关、网页滑块登录、内置 FRP 三段巡览，相机连续横移不停顿 |
| rhythm | `quad-split-parallel-scenes` | 01:45 | 四宫格并行展示搜索、克隆、端口、穿透，整组缓慢推近并轻微旋转 |
| outro | `ui-strip-away-outro` | 01:51 | 四宫格依次向外蒸发，黑场上字标、slogan 与 GitHub 地址定版 |

转场说明：全片没有静止的硬切，所有场景边界都由同一台相机在运动中完成交接
（推近、甩镜、上下推、透视滑入），详见下文“运镜与转场”。

额外保留了 `prompts/data-chart-live-moves.md`、`prompts/interaction-segmented-thumb-hero.md` 等备选提示词。


## 浅色主题与新增镜头

全片统一浅色主题：开场、终端问题段、产品界面和结尾都在同一套浅色底上，
不再出现深色开场后接浅色场景的接缝；强调色统一为品牌蓝 #2f6fed，辅助绿/琥珀/紫只用于状态标签。

本轮补入的六种镜头（提示词已保存到 `prompts/`）：

| 镜头 | 类别 | 时间 | 用法 |
| --- | --- | --- | --- |
| `spotlight-hero-card` | opening | 00:00 | 钨丝聚光锁定 logo，香槟色轮廓扫两圈 |
| `graze-face-tour` | camera | 00:16 | 总览窗口大倾角贴面滑入，落回正视 |
| `autolayout-gap-dial` | interaction | 00:44 | 间距读数、刻度尺和卡片位移同源，推开后弹簧回弹 |
| `print-texture-transitions` | transition | 01:00 | 翻面结束时纸墨圆孔洇开，露出网络拓扑 |
| `beat-step-list-theme-cycle` | rhythm | 01:45 | 四宫格按拍轮换主题色 |
| `light-play-moves` | effects | 全片 | 柔光斑漂移 + 切换时飞线横掠 |

## 旁白

旁白使用用户提供的 TTS 工具：

```text
C:\Users\12948\Desktop\tts-test\mmtts.py
```

配置在 `narration.json`：

- 音色：`Chinese (Mandarin)_Gentle_Senior`
- 语速：`1.0`
- 每个场景单独生成一段 mp3，实际时长记录在 `tts/durations.json`
- 场景之间统一留 0.7 秒气口，总时长 119.981 秒

重新生成：

```powershell
cd promo-video
python generate_tts.py
python build_timeline.py
```

`generate_tts.py` 会跳过已存在的音频；如需全部重生成，先删除 `tts/*.mp3` 和 `tts/durations.json`。
MiniMax 接口有 RPM 限制，脚本内置了 7 秒间隔和限流重试。

## 画面工程

- `index.html` / `style.css` / `promo.js`：纯 HTML/CSS/JS 的确定性动效画面。
- `timeline.js`：由 `build_timeline.py` 生成的场景时间表。
- `logo.svg`：应用图标。
- `audio/final.m4a`：旁白 + BGM 的最终音轨。
- 所有动画状态都是时间 `t` 的纯函数，因此可以逐帧截图，不依赖实时录制。

### 运镜与转场

全片共用一台“相机”：`#stageCamera` 包住所有场景，`CAM_KEYS` 样条曲线让
位移、缩放、旋转的速度连续，场景内部还有各自的推近、俯仰和视差层。
场景边界不再黑场硬切，而是由 `CUTS` 表描述交接方式：

- `zoom`：旧场景推近淡出、新场景从 0.9 倍拉回，像镜头穿过一扇窗口；
- `whip`：旧场景横向甩出、新场景从反方向带透视滑入，配运动模糊；
- `push`：上下推、左右推，跟随内容本身的运动方向；
- 旧场景在新场景完全到位后才退场，保证转场中段不发暗。

预览某一秒：

```powershell
node shot.js 22 47 66 90 108
# 输出 frames/preview-000022.jpg 等
```

预览一段连续运动（把一秒钟按 0.05s 抽帧拼成一张联络表）：

```powershell
node strip.js 16.45 17.25 0.05
# 输出 strip-16.45-17.25.jpg
```

## 渲染成片

```powershell
cd promo-video
node render.js
```

`render.js` 使用本机 Chrome 的 headless 模式，以 1920×1080、30fps 渲染 3600 帧到
`frames/final/`，然后调用 ffmpeg 合成 `promo.mp4`。需要：

- Node.js + `playwright-core`（`npm install` 已安装）
- Chrome（默认路径 `C:\Program Files\Google\Chrome\Application\chrome.exe`）
- ffmpeg / ffprobe 在 PATH 中

如果只想重新编码已有帧：

```powershell
ffmpeg -y -framerate 30 -i frames/final/frame-%05d.jpg -i audio/final.m4a ^
  -c:v libx264 -preset medium -crf 18 -pix_fmt yuv420p ^
  -c:a aac -b:a 192k -shortest -movflags +faststart promo.mp4
```

## 说明

- 画面中的界面是按应用当前设计语言重绘的动效示意，表格和任务数据为演示数据，不是录屏。
- BGM 来自 video-shotcraft 仓库的 `bgm-tech-house.mp3`，按 Mixkit Stock Music Free License 使用，无需署名；
  原授权记录保存在 `audio/ATTRIBUTION.md`。
- 旁白与镜头提示词仅用于本项目宣传；引用 shotcraft 的提示词请遵循其仓库许可。
