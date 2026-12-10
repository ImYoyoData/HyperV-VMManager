#[cfg(target_arch = "wasm32")]
mod imp {
    use core::num::NonZeroU32;

    use anyhow::{anyhow, Context as _};
    use ironrdp::pdu::geometry::{InclusiveRectangle, Rectangle as _};
    use wasm_bindgen::{Clamped, JsCast as _};
    use web_sys::{
        CanvasRenderingContext2d, HtmlCanvasElement, ImageData, WebGl2RenderingContext, WebGlBuffer,
        WebGlContextAttributes, WebGlProgram, WebGlShader, WebGlTexture, WebGlVertexArrayObject,
    };

    const VERTEX_SHADER: &str = r#"#version 300 es
        in vec2 a_position;
        in vec2 a_texcoord;
        out vec2 v_texcoord;

        void main() {
            gl_Position = vec4(a_position, 0.0, 1.0);
            v_texcoord = a_texcoord;
        }
    "#;

    const FRAGMENT_SHADER: &str = r#"#version 300 es
        precision mediump float;
        uniform sampler2D u_texture;
        in vec2 v_texcoord;
        out vec4 out_color;

        void main() {
            // 桌面像素本身是 RGBA，但 RDP 的 alpha 通道没有意义；直接输出不透明。
            out_color = vec4(texture(u_texture, v_texcoord).rgb, 1.0);
        }
    "#;

    /// Web render surface. Prefers WebGL2 texture uploads over `putImageData`, which is
    /// a CPU-side canvas blit and the main bottleneck for large dirty regions.
    pub(crate) struct Canvas {
        canvas: HtmlCanvasElement,
        renderer: Renderer,
    }

    enum Renderer {
        WebGl(WebGlRenderer),
        Canvas2d(CanvasRenderingContext2d),
    }

    struct WebGlRenderer {
        gl: WebGl2RenderingContext,
        program: WebGlProgram,
        vao: WebGlVertexArrayObject,
        buffer: WebGlBuffer,
        texture: WebGlTexture,
        width: NonZeroU32,
        height: NonZeroU32,
    }

    impl Canvas {
        pub(crate) fn new(
            render_canvas: HtmlCanvasElement,
            width: NonZeroU32,
            height: NonZeroU32,
        ) -> anyhow::Result<Self> {
            render_canvas.set_width(width.get());
            render_canvas.set_height(height.get());

            // `getContext` only binds the canvas to one context type. Try WebGL2 first;
            // if it is unavailable, the canvas is still free for the 2D fallback.
            let renderer = match webgl2_context(&render_canvas) {
                Ok(Some(gl)) => Renderer::WebGl(WebGlRenderer::new(gl, width, height)?),
                Ok(None) => Renderer::Canvas2d(context_2d(&render_canvas)?),
                Err(err) => match context_2d(&render_canvas) {
                    // WebGL2 context creation failed before binding anything useful;
                    // keep the session usable with the CPU renderer.
                    Ok(ctx) => Renderer::Canvas2d(ctx),
                    Err(_) => return Err(err),
                },
            };

            Ok(Self {
                canvas: render_canvas,
                renderer,
            })
        }

        /// Resizes the backing store. The WebGL drawing buffer and texture are
        /// reallocated; the 2D context is reset by the canvas resize as before.
        pub(crate) fn resize(&mut self, width: NonZeroU32, height: NonZeroU32) {
            self.canvas.set_width(width.get());
            self.canvas.set_height(height.get());

            if let Renderer::WebGl(renderer) = &mut self.renderer {
                let _ = renderer.resize(width, height);
            }
        }

        /// Uploads a dirty region and draws the desktop quad.
        pub(crate) fn draw(&self, buffer: &mut [u8], region: InclusiveRectangle) -> anyhow::Result<()> {
            match &self.renderer {
                Renderer::WebGl(renderer) => renderer.draw(buffer, region),
                Renderer::Canvas2d(ctx) => {
                    // The framebuffer isn't guaranteed opaque (zero-init columns, QOI-RGBA)
                    // and `put_image_data` stores alpha verbatim.
                    for pixel in buffer.chunks_exact_mut(4) {
                        pixel[3] = 0xFF;
                    }

                    let image = ImageData::new_with_u8_clamped_array_and_sh(
                        Clamped(&*buffer),
                        u32::from(region.width()),
                        u32::from(region.height()),
                    )
                    .map_err(|err| anyhow!("ImageData::new failed: {err:?}"))?;

                    ctx.put_image_data(&image, f64::from(region.left), f64::from(region.top))
                        .map_err(|err| anyhow!("put_image_data failed: {err:?}"))
                }
            }
        }
    }

    impl WebGlRenderer {
        fn new(
            gl: WebGl2RenderingContext,
            width: NonZeroU32,
            height: NonZeroU32,
        ) -> anyhow::Result<Self> {
            let vertex = compile_shader(&gl, WebGl2RenderingContext::VERTEX_SHADER, VERTEX_SHADER)?;
            let fragment = compile_shader(&gl, WebGl2RenderingContext::FRAGMENT_SHADER, FRAGMENT_SHADER)?;

            let program = gl.create_program().ok_or_else(|| anyhow!("create_program failed"))?;
            gl.attach_shader(&program, &vertex);
            gl.attach_shader(&program, &fragment);
            gl.link_program(&program);

            if !gl
                .get_program_parameter(&program, WebGl2RenderingContext::LINK_STATUS)
                .as_bool()
                .unwrap_or(false)
            {
                let log = gl.get_program_info_log(&program).unwrap_or_default();
                return Err(anyhow!("WebGL program link failed: {log}"));
            }

            gl.detach_shader(&program, &vertex);
            gl.detach_shader(&program, &fragment);
            gl.delete_shader(Some(&vertex));
            gl.delete_shader(Some(&fragment));

            let position = gl.get_attrib_location(&program, "a_position");
            let texcoord = gl.get_attrib_location(&program, "a_texcoord");
            if position < 0 || texcoord < 0 {
                return Err(anyhow!("WebGL shader attributes are missing"));
            }

            // Full-screen triangle strip. Texture coordinates are flipped vertically:
            // RDP pixels are top-down, while WebGL texture v=0 is the first uploaded row.
            let vertices = js_sys::Float32Array::from(&[
                -1.0f32, -1.0, 0.0, 1.0, //
                1.0, -1.0, 1.0, 1.0, //
                -1.0, 1.0, 0.0, 0.0, //
                1.0, 1.0, 1.0, 0.0,
            ][..]);

            let buffer = gl.create_buffer().ok_or_else(|| anyhow!("create_buffer failed"))?;
            gl.bind_buffer(WebGl2RenderingContext::ARRAY_BUFFER, Some(&buffer));
            gl.buffer_data_with_array_buffer_view(
                WebGl2RenderingContext::ARRAY_BUFFER,
                &vertices,
                WebGl2RenderingContext::STATIC_DRAW,
            );

            let vao = gl
                .create_vertex_array()
                .ok_or_else(|| anyhow!("create_vertex_array failed"))?;
            gl.bind_vertex_array(Some(&vao));
            gl.enable_vertex_attrib_array(u32::try_from(position).context("position attribute")?);
            gl.vertex_attrib_pointer_with_i32(
                u32::try_from(position).context("position attribute")?,
                2,
                WebGl2RenderingContext::FLOAT,
                false,
                16,
                0,
            );
            gl.enable_vertex_attrib_array(u32::try_from(texcoord).context("texcoord attribute")?);
            gl.vertex_attrib_pointer_with_i32(
                u32::try_from(texcoord).context("texcoord attribute")?,
                2,
                WebGl2RenderingContext::FLOAT,
                false,
                16,
                8,
            );

            let texture = gl.create_texture().ok_or_else(|| anyhow!("create_texture failed"))?;
            gl.active_texture(WebGl2RenderingContext::TEXTURE0);
            gl.bind_texture(WebGl2RenderingContext::TEXTURE_2D, Some(&texture));
            gl.tex_parameteri(
                WebGl2RenderingContext::TEXTURE_2D,
                WebGl2RenderingContext::TEXTURE_MIN_FILTER,
                WebGl2RenderingContext::LINEAR as i32,
            );
            gl.tex_parameteri(
                WebGl2RenderingContext::TEXTURE_2D,
                WebGl2RenderingContext::TEXTURE_MAG_FILTER,
                WebGl2RenderingContext::LINEAR as i32,
            );
            gl.tex_parameteri(
                WebGl2RenderingContext::TEXTURE_2D,
                WebGl2RenderingContext::TEXTURE_WRAP_S,
                WebGl2RenderingContext::CLAMP_TO_EDGE as i32,
            );
            gl.tex_parameteri(
                WebGl2RenderingContext::TEXTURE_2D,
                WebGl2RenderingContext::TEXTURE_WRAP_T,
                WebGl2RenderingContext::CLAMP_TO_EDGE as i32,
            );
            gl.pixel_storei(WebGl2RenderingContext::UNPACK_ALIGNMENT, 1);

            gl.use_program(Some(&program));
            let uniform = gl
                .get_uniform_location(&program, "u_texture")
                .ok_or_else(|| anyhow!("u_texture uniform is missing"))?;
            gl.uniform1i(Some(&uniform), 0);

            let mut renderer = Self {
                gl,
                program,
                vao,
                buffer,
                texture,
                width,
                height,
            };
            renderer.resize(width, height)?;
            Ok(renderer)
        }

        fn resize(&mut self, width: NonZeroU32, height: NonZeroU32) -> anyhow::Result<()> {
            self.width = width;
            self.height = height;

            let width = i32::try_from(width.get()).context("WebGL texture width")?;
            let height = i32::try_from(height.get()).context("WebGL texture height")?;

            self.gl.viewport(0, 0, width, height);
            self.gl.bind_texture(WebGl2RenderingContext::TEXTURE_2D, Some(&self.texture));
            self.gl
                .tex_image_2d_with_i32_and_i32_and_i32_and_format_and_type_and_opt_u8_array(
                    WebGl2RenderingContext::TEXTURE_2D,
                    0,
                    WebGl2RenderingContext::RGBA as i32,
                    width,
                    height,
                    0,
                    WebGl2RenderingContext::RGBA,
                    WebGl2RenderingContext::UNSIGNED_BYTE,
                    None,
                )
                .map_err(|err| anyhow!("WebGL texture allocation failed: {err:?}"))?;

            self.gl
                .clear_color(0.0, 0.0, 0.0, 1.0);
            self.gl.clear(WebGl2RenderingContext::COLOR_BUFFER_BIT);
            Ok(())
        }

        fn draw(&self, buffer: &mut [u8], region: InclusiveRectangle) -> anyhow::Result<()> {
            let left = i32::from(region.left);
            let top = i32::from(region.top);
            let width = i32::from(region.width());
            let height = i32::from(region.height());

            self.gl
                .bind_texture(WebGl2RenderingContext::TEXTURE_2D, Some(&self.texture));
            self.gl
                .tex_sub_image_2d_with_i32_and_i32_and_u32_and_type_and_opt_u8_array(
                    WebGl2RenderingContext::TEXTURE_2D,
                    0,
                    left,
                    top,
                    width,
                    height,
                    WebGl2RenderingContext::RGBA,
                    WebGl2RenderingContext::UNSIGNED_BYTE,
                    Some(&*buffer),
                )
                .map_err(|err| anyhow!("WebGL texture upload failed: {err:?}"))?;

            self.gl.use_program(Some(&self.program));
            self.gl.bind_vertex_array(Some(&self.vao));
            self.gl
                .draw_arrays(WebGl2RenderingContext::TRIANGLE_STRIP, 0, 4);
            Ok(())
        }
    }

    fn compile_shader(
        gl: &WebGl2RenderingContext,
        kind: u32,
        source: &str,
    ) -> anyhow::Result<WebGlShader> {
        let shader = gl.create_shader(kind).ok_or_else(|| anyhow!("create_shader failed"))?;
        gl.shader_source(&shader, source);
        gl.compile_shader(&shader);

        if !gl
            .get_shader_parameter(&shader, WebGl2RenderingContext::COMPILE_STATUS)
            .as_bool()
            .unwrap_or(false)
        {
            let log = gl.get_shader_info_log(&shader).unwrap_or_default();
            return Err(anyhow!("WebGL shader compile failed: {log}"));
        }

        Ok(shader)
    }

    fn webgl2_context(canvas: &HtmlCanvasElement) -> anyhow::Result<Option<WebGl2RenderingContext>> {
        let attributes = WebGlContextAttributes::new();
        attributes.set_alpha(false);
        attributes.set_antialias(false);
        attributes.set_depth(false);
        attributes.set_stencil(false);
        // 缩略图和首帧检测会在稍后通过 drawImage 读取画布；不保留绘制缓冲
        // 时浏览器合成后会把它清空，读出来就是全黑。
        attributes.set_preserve_drawing_buffer(true);

        let context = canvas
            .get_context_with_context_options("webgl2", &attributes)
            .map_err(|err| anyhow!("get_context(\"webgl2\") failed: {err:?}"))?;

        match context {
            Some(context) => context
                .dyn_into::<WebGl2RenderingContext>()
                .map(Some)
                .map_err(|_| anyhow!("webgl2 context has an unexpected type")),
            None => Ok(None),
        }
    }

    fn context_2d(canvas: &HtmlCanvasElement) -> anyhow::Result<CanvasRenderingContext2d> {
        canvas
            .get_context("2d")
            .map_err(|err| anyhow!("get_context(\"2d\") failed: {err:?}"))?
            .ok_or_else(|| anyhow!("canvas has no 2d context"))?
            .dyn_into::<CanvasRenderingContext2d>()
            .map_err(|_| anyhow!("2d context is not a CanvasRenderingContext2d"))
    }
}

#[cfg(not(target_arch = "wasm32"))]
mod imp {
    use core::num::NonZeroU32;

    use ironrdp::pdu::geometry::InclusiveRectangle;

    pub(crate) struct Canvas;

    impl Canvas {
        pub(crate) fn new(
            _: web_sys::HtmlCanvasElement,
            _: NonZeroU32,
            _: NonZeroU32,
        ) -> anyhow::Result<Self> {
            unimplemented!("web canvas is only available on wasm32")
        }

        pub(crate) fn resize(&mut self, _: NonZeroU32, _: NonZeroU32) {
            unimplemented!("web canvas is only available on wasm32")
        }

        pub(crate) fn draw(&self, _: &mut [u8], _: InclusiveRectangle) -> anyhow::Result<()> {
            unimplemented!("web canvas is only available on wasm32")
        }
    }
}

pub(crate) use imp::Canvas;
