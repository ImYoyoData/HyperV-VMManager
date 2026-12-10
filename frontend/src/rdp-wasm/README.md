# IronRDP Web（自编译）

这里放的是根据 IronRDP 源码自行编译的 WebAssembly 客户端，用来替代 npm 上的
`@devolutions/iron-remote-desktop-rdp`。

## 来源

- 仓库：https://github.com/Devolutions/IronRDP
- 提交：`ff5fdbd89bbe780938d48e61d8b8b936c7544555`（对应 npm 包 0.9.0 的构建源码）
- crate：`crates/ironrdp-web`
- 许可：MIT OR Apache-2.0（见同目录 LICENSE-MIT / LICENSE-APACHE）

## 和上游的差异

只改了 `crates/ironrdp-web/src/canvas.rs` 和该 crate 的 `Cargo.toml`：

- `Canvas` 优先创建 WebGL2 上下文，把每个脏区域用 `texSubImage2D` 上传到
  GPU 纹理，再绘制一个全屏 quad；不再对每个脏区域调用 `putImageData`。
- WebGL2 不可用时自动退回原来的 2D `putImageData` 路径。
- WebGL 上下文保留 `preserveDrawingBuffer`，因为前端会通过 `drawImage`
  读取画布做首帧检测和缩略图。
- 增加 web-sys 的 WebGL 相关 feature。

改好的 `canvas.rs` 放在 `patches/canvas.rs`，可以直接覆盖到
`crates/ironrdp-web/src/canvas.rs` 后重建。

`crates/ironrdp-web/Cargo.toml` 的 `web-sys` features 需要追加：

```toml
"WebGl2RenderingContext",
"WebGlBuffer",
"WebGlContextAttributes",
"WebGlProgram",
"WebGlShader",
"WebGlTexture",
"WebGlUniformLocation",
"WebGlVertexArrayObject",
```

## 构建命令

在 IronRDP 源码根目录执行：

```powershell
Set-Location crates/ironrdp-web
$env:RUSTFLAGS='-Ctarget-feature=+simd128,+bulk-memory --cfg getrandom_backend="wasm_js" -Copt-level=s -Ccodegen-units=1 -Cllvm-args=-enable-dfa-jump-thread'
wasm-pack build --target web
```

如果 `wasm-pack` 下载 binaryen 失败，可以手动执行：

```powershell
wasm-opt -Oz --enable-simd --enable-bulk-memory -o ironrdp_web_bg.wasm ironrdp_web_bg.wasm
```

然后把 `pkg/` 下的 `ironrdp_web.js`、`ironrdp_web.d.ts`、`ironrdp_web_bg.wasm`
复制到这里，并在 `ironrdp_web.js` 顶部加入：

```js
import wasmUrl from './ironrdp_web_bg.wasm?url';
```

再把它里面的 `new URL('ironrdp_web_bg.wasm', import.meta.url)` 替换成 `wasmUrl`。

`index.ts` 是本项目使用的最小封装，负责按需 fetch WASM、初始化日志和暴露
远程桌面需要的 extension 函数。
