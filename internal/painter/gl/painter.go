// Package gl provides a full Fyne render implementation using system OpenGL libraries.
package gl

import (
	"fmt"
	"image"

	fyne "github.com/alexballas/refyne/v2"
	"github.com/alexballas/refyne/v2/canvas"
	"github.com/alexballas/refyne/v2/internal"
	"github.com/alexballas/refyne/v2/internal/driver"
	paint "github.com/alexballas/refyne/v2/internal/painter"
	"github.com/alexballas/refyne/v2/theme"
)

// Painter defines the functionality of our OpenGL based renderer
type Painter interface {
	// Init tell a new painter to initialise, usually called after a context is available
	Init()
	// Capture requests that the specified canvas be drawn to an in-memory image
	Capture(fyne.Canvas) image.Image
	// CaptureBack reads the frame just painted into the back buffer; the
	// caller paints the canvas first (see glCanvas.Capture).
	CaptureBack(fyne.Canvas) image.Image
	// Clear tells our painter to prepare a fresh paint
	Clear()
	// SetTransparentBackground makes Clear use a transparent black background.
	// Wayland presents ARGB buffers with premultiplied alpha, so RGB must also be
	// zero wherever alpha is zero.
	SetTransparentBackground(bool)
	// SetPreserveFramebufferAlpha keeps the framebuffer alpha channel opaque
	// where content is drawn. Required for windows presented on an
	// alpha-capable (ARGB) surface — e.g. Wayland client-side decorations —
	// so that straight-alpha blending of semi-transparent content does not
	// erode the surface alpha and leave those areas see-through.
	SetPreserveFramebufferAlpha(bool)
	// Free is used to indicate that a certain canvas object is no longer needed
	Free(fyne.CanvasObject)
	// Paint a single fyne.CanvasObject but not its children.
	Paint(fyne.CanvasObject, fyne.Position, fyne.Size, *internal.ClipItem)
	// SetFrameBufferScale tells us when we have more than 1 framebuffer pixel for each output pixel
	SetFrameBufferScale(float32)
	// SetOutputSize is used to change the resolution of our output viewport
	SetOutputSize(int, int)
	// StartClipping tells us that the following paint actions should be clipped to the specified area.
	StartClipping(fyne.Position, fyne.Size)
	// StopClipping stops clipping paint actions.
	StopClipping()
	// FlushGlyphs draws the batched text, rectangles and lines queued so far. It
	// must be called once a frame's tree walk is done.
	FlushGlyphs()
}

// NewPainter creates a new GL based renderer for the provided canvas.
// If it is a master painter it will also initialise OpenGL
func NewPainter(c fyne.Canvas, ctx driver.WithContext) Painter {
	p := &painter{canvas: c, contextProvider: ctx}
	p.SetFrameBufferScale(1.0)
	return p
}

type painter struct {
	canvas                  fyne.Canvas
	ctx                     context
	contextProvider         driver.WithContext
	program                 ProgramState
	blurProgram             ProgramState
	lineProgram             ProgramState
	rectangleProgram        ProgramState
	roundRectangleProgram   ProgramState
	polygonProgram          ProgramState
	arcProgram              ProgramState
	bezierCurveProgram      ProgramState
	arbitraryPolygonProgram ProgramState
	ellipseProgram          ProgramState
	glyphProgram            ProgramState
	shaderPrograms          map[string]*shaderState
	texScale                float32
	pixScale                float32 // pre-calculate scale*texScale for each draw
	transparentBackground   bool
	preserveAlpha           bool
	blurSnapTex             Texture
	blurSnapTexValid        bool
	blurSnapW, blurSnapH    int
	blurKernelTex           Texture
	blurKernelTexValid      bool
	blurKernelRadius        float32
	fbHeight                int

	// scissor is the clip the next draw must be cut to, and glScissor the one
	// the context has, valid while glScissorKnown is set. Starting a clip only
	// records the request and syncScissor hands it to GL before a draw, so the
	// clips of containers whose content is culled or empty cost no GL calls.
	// Stopping clipping reaches GL at once and forgets the rectangle: a frame
	// ends with the test off, as a driver clearing the screen itself or a new
	// context expects.
	scissor, glScissor scissorState
	glScissorKnown     bool

	// The glyph atlas and the batch of quads and lines drawn out of it; see
	// atlas.go. glyphPending and linePending hold queued vertices,
	// glyphVertexFloats and lineVertexFloats each, and quadScratch one
	// string's quads, reused from string to string.
	atlas         paint.GlyphAtlas
	atlasTex      Texture
	atlasTexValid bool
	glyphPending  []float32
	linePending   []float32
	quadScratch   []paint.GlyphQuad

	// uniforms and attributes resolved once in resolveUniforms, so per-draw
	// updates avoid map[string] lookups.
	uniforms resolvedUniforms

	// vertexScratch backs the slices returned by the coord helpers
	// (lineCoords, rectCoords, vecRectCoordsWithPadAndShadow). The painter is
	// single-threaded per GL context and updateBuffer copies the data out
	// synchronously, so one scratch array per painter avoids a per-draw
	// allocation. No returned slice may be used after the next helper call.
	// It is a separate pointer-free allocation rather than an inline array:
	// the slice is handed to C via glBufferData, and cgo rejects pointers
	// into an allocation that also contains Go pointers (as this struct does).
	vertexScratch *[24]float32
}

// scratch returns the empty vertex scratch slice, allocating its backing
// array on first use.
func (p *painter) scratch() []float32 {
	if p.vertexScratch == nil {
		p.vertexScratch = new([24]float32)
	}
	return p.vertexScratch[:0]
}

// resolvedUniforms holds the uniform and attribute handles of every program,
// looked up once at Init time (see resolveUniforms).
type resolvedUniforms struct {
	simple struct {
		alpha, cornerRadius, size, inset *UniformState
		vert, vertTexCoord               Attribute
	}
	blur struct {
		radius, size, direction, sampleScale, cornerRadius, tex, kernelTex *UniformState
		vert, vertTexCoord                                                 Attribute
	}
	line struct {
		vert, normal, vertColor, lineStyle Attribute
	}
	glyph struct {
		vert, vertTexCoord, vertColor Attribute
	}
	rect struct {
		frameSize, rectCoords, strokeWidth, fillColor, strokeColor, addShadow, shadowBlurRadius, shadowSpread, shadowOffset, shadowColor, shadowType *UniformState
		vert, normal                                                                                                                                 Attribute
	}
	roundRect struct {
		frameSize, rectCoords, strokeWidthHalf, rectSizeHalf, radius, edgeSoftness, fillColor, strokeColor, addShadow, shadowBlurRadius, shadowSpread, shadowOffset, shadowColor, shadowType *UniformState
		vert, normal                                                                                                                                                                         Attribute
	}
	polygon struct {
		frameSize, rectCoords, edgeSoftness, outerRadius, angle, sides, cornerRadius, strokeWidth, fillColor, strokeColor *UniformState
		vert, normal                                                                                                      Attribute
	}
	arbitraryPolygon struct {
		frameSize, rectCoords, edgeSoftness, vertexCount, vertices, cornerRadii, fillColor, strokeColor, strokeWidth *UniformState
		vert, normal                                                                                                 Attribute
	}
	arc struct {
		frameSize, rectCoords, innerRadius, outerRadius, startAngle, endAngle, edgeSoftness, cornerRadius, strokeWidth, fillColor, strokeColor *UniformState
		vert, normal                                                                                                                           Attribute
	}
	bezier struct {
		frameSize, rectCoords, edgeSoftness, startPoint, endPoint, numControlPoints, controlPoint1, controlPoint2, strokeWidthHalf, strokeColor *UniformState
		vert, normal                                                                                                                            Attribute
	}
	ellipse struct {
		frameSize, rectCoords, strokeWidth, radius, angle, fillColor, strokeColor, edgeSoftness, addShadow, shadowBlurRadius, shadowSpread, shadowOffset, shadowColor, shadowType *UniformState
		vert, normal                                                                                                                                                              Attribute
	}
}

// resolveUniforms caches uniform and attribute handles in typed fields so the
// draw functions do not hash strings per object per frame. It must run after
// the program states have been created (i.e. at the end of Init).
func (p *painter) resolveUniforms() {
	u := &p.uniforms

	s := &p.program
	u.simple.alpha = s.uniforms["alpha"]
	u.simple.cornerRadius = s.uniforms["cornerRadius"]
	u.simple.size = s.uniforms["size"]
	u.simple.inset = s.uniforms["inset"]
	u.simple.vert = s.attributes["vert"]
	u.simple.vertTexCoord = s.attributes["vertTexCoord"]

	bl := &p.blurProgram
	u.blur.radius = bl.uniforms["radius"]
	u.blur.size = bl.uniforms["size"]
	u.blur.direction = bl.uniforms["direction"]
	u.blur.sampleScale = bl.uniforms["sampleScale"]
	u.blur.cornerRadius = bl.uniforms["cornerRadius"]
	u.blur.tex = bl.uniforms["tex"]
	u.blur.kernelTex = bl.uniforms["kernelTex"]
	u.blur.vert = bl.attributes["vert"]
	u.blur.vertTexCoord = bl.attributes["vertTexCoord"]

	l := &p.lineProgram
	u.line.vert = l.attributes["vert"]
	u.line.normal = l.attributes["normal"]
	u.line.vertColor = l.attributes["vertColor"]
	u.line.lineStyle = l.attributes["lineStyle"]

	g := &p.glyphProgram
	u.glyph.vert = g.attributes["vert"]
	u.glyph.vertTexCoord = g.attributes["vertTexCoord"]
	u.glyph.vertColor = g.attributes["vertColor"]

	r := &p.rectangleProgram
	u.rect.frameSize = r.uniforms["frame_size"]
	u.rect.rectCoords = r.uniforms["rect_coords"]
	u.rect.strokeWidth = r.uniforms["stroke_width"]
	u.rect.fillColor = r.uniforms["fill_color"]
	u.rect.strokeColor = r.uniforms["stroke_color"]
	u.rect.addShadow = r.uniforms["add_shadow"]
	u.rect.shadowBlurRadius = r.uniforms["shadow_blur_radius"]
	u.rect.shadowSpread = r.uniforms["shadow_spread"]
	u.rect.shadowOffset = r.uniforms["shadow_offset"]
	u.rect.shadowColor = r.uniforms["shadow_color"]
	u.rect.shadowType = r.uniforms["shadow_type"]
	u.rect.vert = r.attributes["vert"]
	u.rect.normal = r.attributes["normal"]

	rr := &p.roundRectangleProgram
	u.roundRect.frameSize = rr.uniforms["frame_size"]
	u.roundRect.rectCoords = rr.uniforms["rect_coords"]
	u.roundRect.strokeWidthHalf = rr.uniforms["stroke_width_half"]
	u.roundRect.rectSizeHalf = rr.uniforms["rect_size_half"]
	u.roundRect.radius = rr.uniforms["radius"]
	u.roundRect.edgeSoftness = rr.uniforms["edge_softness"]
	u.roundRect.fillColor = rr.uniforms["fill_color"]
	u.roundRect.strokeColor = rr.uniforms["stroke_color"]
	u.roundRect.addShadow = rr.uniforms["add_shadow"]
	u.roundRect.shadowBlurRadius = rr.uniforms["shadow_blur_radius"]
	u.roundRect.shadowSpread = rr.uniforms["shadow_spread"]
	u.roundRect.shadowOffset = rr.uniforms["shadow_offset"]
	u.roundRect.shadowColor = rr.uniforms["shadow_color"]
	u.roundRect.shadowType = rr.uniforms["shadow_type"]
	u.roundRect.vert = rr.attributes["vert"]
	u.roundRect.normal = rr.attributes["normal"]

	pg := &p.polygonProgram
	u.polygon.frameSize = pg.uniforms["frame_size"]
	u.polygon.rectCoords = pg.uniforms["rect_coords"]
	u.polygon.edgeSoftness = pg.uniforms["edge_softness"]
	u.polygon.outerRadius = pg.uniforms["outer_radius"]
	u.polygon.angle = pg.uniforms["angle"]
	u.polygon.sides = pg.uniforms["sides"]
	u.polygon.cornerRadius = pg.uniforms["corner_radius"]
	u.polygon.strokeWidth = pg.uniforms["stroke_width"]
	u.polygon.fillColor = pg.uniforms["fill_color"]
	u.polygon.strokeColor = pg.uniforms["stroke_color"]
	u.polygon.vert = pg.attributes["vert"]
	u.polygon.normal = pg.attributes["normal"]

	ap := &p.arbitraryPolygonProgram
	u.arbitraryPolygon.frameSize = ap.uniforms["frame_size"]
	u.arbitraryPolygon.rectCoords = ap.uniforms["rect_coords"]
	u.arbitraryPolygon.edgeSoftness = ap.uniforms["edge_softness"]
	u.arbitraryPolygon.vertexCount = ap.uniforms["vertex_count"]
	u.arbitraryPolygon.vertices = ap.uniforms["vertices"]
	u.arbitraryPolygon.cornerRadii = ap.uniforms["corner_radii"]
	u.arbitraryPolygon.fillColor = ap.uniforms["fill_color"]
	u.arbitraryPolygon.strokeColor = ap.uniforms["stroke_color"]
	u.arbitraryPolygon.strokeWidth = ap.uniforms["stroke_width"]
	u.arbitraryPolygon.vert = ap.attributes["vert"]
	u.arbitraryPolygon.normal = ap.attributes["normal"]

	a := &p.arcProgram
	u.arc.frameSize = a.uniforms["frame_size"]
	u.arc.rectCoords = a.uniforms["rect_coords"]
	u.arc.innerRadius = a.uniforms["inner_radius"]
	u.arc.outerRadius = a.uniforms["outer_radius"]
	u.arc.startAngle = a.uniforms["start_angle"]
	u.arc.endAngle = a.uniforms["end_angle"]
	u.arc.edgeSoftness = a.uniforms["edge_softness"]
	u.arc.cornerRadius = a.uniforms["corner_radius"]
	u.arc.strokeWidth = a.uniforms["stroke_width"]
	u.arc.fillColor = a.uniforms["fill_color"]
	u.arc.strokeColor = a.uniforms["stroke_color"]
	u.arc.vert = a.attributes["vert"]
	u.arc.normal = a.attributes["normal"]

	b := &p.bezierCurveProgram
	u.bezier.frameSize = b.uniforms["frame_size"]
	u.bezier.rectCoords = b.uniforms["rect_coords"]
	u.bezier.edgeSoftness = b.uniforms["edge_softness"]
	u.bezier.startPoint = b.uniforms["start_point"]
	u.bezier.endPoint = b.uniforms["end_point"]
	u.bezier.numControlPoints = b.uniforms["num_control_points"]
	u.bezier.controlPoint1 = b.uniforms["control_point1"]
	u.bezier.controlPoint2 = b.uniforms["control_point2"]
	u.bezier.strokeWidthHalf = b.uniforms["stroke_width_half"]
	u.bezier.strokeColor = b.uniforms["stroke_color"]
	u.bezier.vert = b.attributes["vert"]
	u.bezier.normal = b.attributes["normal"]

	e := &p.ellipseProgram
	u.ellipse.frameSize = e.uniforms["frame_size"]
	u.ellipse.rectCoords = e.uniforms["rect_coords"]
	u.ellipse.strokeWidth = e.uniforms["stroke_width"]
	u.ellipse.radius = e.uniforms["radius"]
	u.ellipse.angle = e.uniforms["angle"]
	u.ellipse.fillColor = e.uniforms["fill_color"]
	u.ellipse.strokeColor = e.uniforms["stroke_color"]
	u.ellipse.edgeSoftness = e.uniforms["edge_softness"]
	u.ellipse.addShadow = e.uniforms["add_shadow"]
	u.ellipse.shadowBlurRadius = e.uniforms["shadow_blur_radius"]
	u.ellipse.shadowSpread = e.uniforms["shadow_spread"]
	u.ellipse.shadowOffset = e.uniforms["shadow_offset"]
	u.ellipse.shadowColor = e.uniforms["shadow_color"]
	u.ellipse.shadowType = e.uniforms["shadow_type"]
	u.ellipse.vert = e.attributes["vert"]
	u.ellipse.normal = e.attributes["normal"]
}

type ProgramState struct {
	ref         Program
	buff        Buffer
	uniforms    map[string]*UniformState
	attributes  map[string]Attribute
	unsupported bool
}

type UniformState struct {
	ref   Uniform
	prev  [4]float32
	prevv []float32
}

func (p *painter) SetUniform1f(u *UniformState, v float32) {
	if u.prev[0] == v {
		return
	}
	u.prev[0] = v
	p.ctx.Uniform1f(u.ref, v)
}

func (p *painter) SetUniform1i(u *UniformState, v int32) {
	fv := float32(v)
	if u.prev[0] == fv {
		return
	}
	u.prev[0] = fv
	p.ctx.Uniform1i(u.ref, v)
}

func (p *painter) SetUniform1fv(u *UniformState, v []float32) {
	if float32SlicesEqual(u.prevv, v) {
		return
	}
	u.prevv = append(u.prevv[:0], v...)
	p.ctx.Uniform1fv(u.ref, v)
}

func (p *painter) SetUniform2f(u *UniformState, v0, v1 float32) {
	if u.prev[0] == v0 && u.prev[1] == v1 {
		return
	}
	u.prev[0] = v0
	u.prev[1] = v1
	p.ctx.Uniform2f(u.ref, v0, v1)
}

func (p *painter) SetUniform2fv(u *UniformState, v []float32) {
	if float32SlicesEqual(u.prevv, v) {
		return
	}
	u.prevv = append(u.prevv[:0], v...)
	p.ctx.Uniform2fv(u.ref, v)
}

func (p *painter) SetUniform4f(u *UniformState, v0, v1, v2, v3 float32) {
	if u.prev[0] == v0 && u.prev[1] == v1 && u.prev[2] == v2 && u.prev[3] == v3 {
		return
	}
	u.prev[0] = v0
	u.prev[1] = v1
	u.prev[2] = v2
	u.prev[3] = v3
	p.ctx.Uniform4f(u.ref, v0, v1, v2, v3)
}

func (p *painter) setProgramUniform1f(pState ProgramState, name string, v float32) {
	p.SetUniform1f(p.getUniformLocation(pState, name), v)
}

func (p *painter) setProgramUniform1i(pState ProgramState, name string, v int32) {
	p.SetUniform1i(p.getUniformLocation(pState, name), v)
}

func (p *painter) getUniformLocation(pState ProgramState, name string) *UniformState {
	u, ok := pState.uniforms[name]
	if !ok {
		u = &UniformState{ref: p.ctx.GetUniformLocation(pState.ref, name)}
		pState.uniforms[name] = u
	}

	return u
}

func (p *painter) getAttribLocation(pState ProgramState, name string) Attribute {
	a, ok := pState.attributes[name]
	if !ok {
		a = p.ctx.GetAttribLocation(pState.ref, name)
		p.ctx.EnableVertexAttribArray(a)
		pState.attributes[name] = a
	}

	return a
}

// shaderState caches a user shader's compiled program and uploaded textures.
// valid is false when the source failed to compile, so the failure is cached.
type shaderState struct {
	program  ProgramState
	valid    bool
	textures map[string]*shaderTexture
}

type shaderTexture struct {
	tex Texture
	src image.Image
}

func float32SlicesEqual(a, b []float32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (p *painter) UpdateVertexArray(a Attribute, size, stride, offset int) {
	p.ctx.VertexAttribPointerWithOffset(a, size, float, false, stride*floatSize, offset*floatSize)
	p.logError()
}

// Declare conformity to Painter interface
var _ Painter = (*painter)(nil)

func (p *painter) SetTransparentBackground(transparent bool) {
	p.transparentBackground = transparent
}

func (p *painter) SetPreserveFramebufferAlpha(preserve bool) {
	p.preserveAlpha = preserve
}

// blendFunc applies the requested colour blend factors. When rendering to an
// alpha-capable surface (transparent background, or an ARGB Wayland surface),
// the alpha channel is blended separately with (ONE, ONE_MINUS_SRC_ALPHA) so it
// accumulates toward opaque: drawing opaque content yields alpha 1 and
// semi-transparent content over an opaque body keeps alpha 1, while areas with
// nothing drawn (the rounded corners) stay fully transparent. The colour
// channels are unaffected, so visuals are identical to the plain BlendFunc.
func (p *painter) blendFunc(srcFactor, dstFactor uint32) {
	if p.preserveAlpha || p.transparentBackground {
		p.ctx.BlendFuncSeparate(srcFactor, dstFactor, one, oneMinusSrcAlpha)
		return
	}
	p.ctx.BlendFunc(srcFactor, dstFactor)
}

func (p *painter) Clear() {
	// Anything still queued belongs to a frame that is about to be wiped.
	p.glyphPending = p.glyphPending[:0]
	p.linePending = p.linePending[:0]
	// The last frame's closing StopClipping may not have reached the context.
	p.syncScissor()
	if p.transparentBackground {
		p.ctx.ClearColor(0, 0, 0, 0)
		p.ctx.Clear(bitColorBuffer | bitDepthBuffer)
		p.logError()
		return
	}

	r, g, b, a := theme.Color(theme.ColorNameBackground).RGBA()
	p.ctx.ClearColor(float32(r)/max16bit, float32(g)/max16bit, float32(b)/max16bit, float32(a)/max16bit)
	p.ctx.Clear(bitColorBuffer | bitDepthBuffer)
	p.logError()
}

func (p *painter) Free(obj fyne.CanvasObject) {
	p.freeTexture(obj)
}

func (p *painter) Paint(obj fyne.CanvasObject, pos fyne.Position, frame fyne.Size, clip *internal.ClipItem) {
	if !obj.Visible() {
		return
	}
	// Text is culled by drawText against its rendered size, which can exceed obj.Size().
	if _, ok := obj.(*canvas.Text); !ok && outsideClip(obj, pos, frame, clip) {
		return
	}
	p.drawObject(obj, pos, frame, clip)
}

// outsideClip reports whether nothing obj draws can land inside the clip (or the
// frame when unclipped), so that objects scrolled out of view cost no GL calls.
func outsideClip(obj fyne.CanvasObject, pos fyne.Position, frame fyne.Size, clip *internal.ClipItem) bool {
	var clipPos fyne.Position
	clipSize := frame
	if clip != nil {
		clipPos, clipSize = clip.Rect()
	}
	size := obj.Size()
	pad := drawOverflow(obj)
	return pos.Y-pad[1] > clipPos.Y+clipSize.Height || pos.Y+size.Height+pad[3] < clipPos.Y ||
		pos.X-pad[0] > clipPos.X+clipSize.Width || pos.X+size.Width+pad[2] < clipPos.X
}

// drawOverflow returns how far (left, top, right, bottom) obj may draw outside its
// bounds: shadows, strokes and the anti-aliased edge, plus a pixel of slack.
func drawOverflow(obj fyne.CanvasObject) [4]float32 {
	var stroke float32
	var shadow canvas.Shadow
	switch o := obj.(type) {
	case *canvas.Rectangle:
		stroke, shadow = o.StrokeWidth, o.Shadow
	case *canvas.Circle:
		stroke, shadow = o.StrokeWidth, o.Shadow
	case *canvas.Ellipse:
		stroke, shadow = o.StrokeWidth, o.Shadow
	case *canvas.Line:
		stroke = o.StrokeWidth
	case *canvas.Arc:
		stroke = o.StrokeWidth
	case *canvas.RegularPolygon:
		stroke = o.StrokeWidth
	case *canvas.ArbitraryPolygon:
		stroke = o.StrokeWidth
	case *canvas.BezierCurve:
		stroke = o.StrokeWidth
	}
	pad := paint.GetShadowPaddings(shadow)
	for i := range pad {
		pad[i] += stroke + edgeSoftness + 1
	}
	return pad
}

func (p *painter) SetFrameBufferScale(scale float32) {
	p.texScale = scale
	p.pixScale = p.canvas.Scale() * p.texScale
}

func (p *painter) SetOutputSize(width, height int) {
	p.ctx.Viewport(0, 0, width, height)
	p.fbHeight = height
	p.logError()
}

// scissorState is a scissor test setting: off, or on with a rectangle in
// framebuffer pixels.
type scissorState struct {
	enabled    bool
	x, y, w, h int32
}

func (p *painter) StartClipping(pos fyne.Position, size fyne.Size) {
	p.FlushGlyphs() // queued quads belong to the outgoing scissor rectangle
	x := p.textureScale(pos.X)
	y := p.textureScale(p.canvas.Size().Height - pos.Y - size.Height)
	w := p.textureScale(size.Width)
	h := p.textureScale(size.Height)
	p.scissor = scissorState{enabled: true, x: int32(x), y: int32(y), w: int32(w), h: int32(h)}
}

func (p *painter) StopClipping() {
	p.FlushGlyphs() // as in StartClipping: draw under the rectangle still in force
	p.scissor.enabled = false
	p.ctx.Disable(scissorTest)
	p.logError()
	p.glScissorKnown = false
}

// syncScissor applies the requested clip to the context if it differs from
// what the context has. Everything the scissor test affects, draws and clears,
// calls it first.
func (p *painter) syncScissor() {
	want := p.scissor
	if p.glScissorKnown && want == p.glScissor {
		return
	}
	if !want.enabled {
		p.ctx.Disable(scissorTest)
		p.glScissor.enabled = false
	} else {
		have := p.glScissor
		if !p.glScissorKnown || want.x != have.x || want.y != have.y || want.w != have.w || want.h != have.h {
			p.ctx.Scissor(want.x, want.y, want.w, want.h)
		}
		if !p.glScissorKnown || !have.enabled {
			p.ctx.Enable(scissorTest)
		}
		p.glScissor = want
	}
	p.glScissorKnown = true
	p.logError()
}

// drawArrays draws from the bound buffers under the requested clip.
func (p *painter) drawArrays(mode uint32, first, count int) {
	p.syncScissor()
	p.ctx.DrawArrays(mode, first, count)
}

func (p *painter) compileShader(source string, shaderType uint32) (Shader, error) {
	shader := p.ctx.CreateShader(shaderType)

	p.ctx.ShaderSource(shader, source)
	p.logError()
	p.ctx.CompileShader(shader)
	p.logError()

	info := p.ctx.GetShaderInfoLog(shader)
	if p.ctx.GetShaderi(shader, compileStatus) == glFalse {
		p.ctx.DeleteShader(shader)
		return noShader, fmt.Errorf("failed to compile OpenGL shader:\n%s\n>>> SHADER SOURCE\n%s\n<<< SHADER SOURCE", info, source)
	}

	// The info is probably a null terminated string.
	// An empty info has been seen as "\x00" or "\x00\x00".
	if len(info) > 0 && info != "\x00" && info != "\x00\x00" {
		fmt.Printf("OpenGL shader compilation output:\n%s\n>>> SHADER SOURCE\n%s\n<<< SHADER SOURCE\n", info, source)
	}

	return shader, nil
}

func (p *painter) createProgram(shaderFilename string) Program {
	// Why a switch over a filename?
	// Because this allows for a minimal change, once we reach Go 1.16 and use go:embed instead of
	// fyne bundle.
	vertexSrc, fragmentSrc := shaderSourceNamed(shaderFilename)
	if vertexSrc == nil {
		panic("shader not found: " + shaderFilename)
	}

	prog, err := p.createProgramFromSource(shaderFilename, vertexSrc, fragmentSrc)
	if err != nil {
		panic(err)
	}

	return prog
}

// initOptionalProgram compiles a program whose canvas primitive can be skipped
// when unsupported by the current driver.
func (p *painter) initOptionalProgram(shaderFilename string, bufferSize int, uniformNames, attributeNames []string) ProgramState {
	state := ProgramState{
		uniforms:   make(map[string]*UniformState),
		attributes: make(map[string]Attribute),
	}

	vertexSrc, fragmentSrc := shaderSourceNamed(shaderFilename)
	if vertexSrc == nil {
		panic("shader not found: " + shaderFilename)
	}

	prog, err := p.createProgramFromSource(shaderFilename, vertexSrc, fragmentSrc)
	if err != nil {
		state.unsupported = true
		fyne.LogError("optional OpenGL shader disabled", err)
		return state
	}

	state.ref = prog
	state.buff = p.createBuffer(bufferSize)
	p.getUniformLocations(state, uniformNames...)
	p.enableAttribArrays(state, attributeNames...)
	return state
}

func (p *painter) initBlurProgram(shaderFilename string) {
	p.blurProgram = p.initOptionalProgram(
		shaderFilename,
		20,
		[]string{"radius", "size", "direction", "sampleScale", "cornerRadius", "tex", "kernelTex"},
		[]string{"vert", "vertTexCoord"},
	)
}

func (p *painter) initArbitraryPolygonProgram(shaderFilename string) {
	p.arbitraryPolygonProgram = p.initOptionalProgram(
		shaderFilename,
		16,
		[]string{"frame_size", "rect_coords", "edge_softness", "vertex_count", "vertices", "corner_radii", "fill_color", "stroke_color", "stroke_width"},
		[]string{"vert", "normal"},
	)
}

func (p *painter) initEllipseProgram(shaderFilename string) {
	p.ellipseProgram = p.initOptionalProgram(
		shaderFilename,
		16,
		[]string{"frame_size", "rect_coords", "stroke_width", "radius", "angle", "fill_color", "stroke_color", "edge_softness", "add_shadow", "shadow_blur_radius", "shadow_spread", "shadow_offset", "shadow_color", "shadow_type"},
		[]string{"vert", "normal"},
	)
}

// initGlyphProgram compiles the program batched text and plain rectangles are
// drawn with. It is optional: without it both take their unbatched paths.
func (p *painter) initGlyphProgram(shaderFilename string) {
	p.glyphProgram = p.initOptionalProgram(
		shaderFilename,
		6*glyphVertexFloats,
		nil,
		[]string{"vert", "vertTexCoord", "vertColor"},
	)
}

// createProgramFromSource compiles and links the given vertex and fragment shader sources
// into a program. Unlike createProgram it returns an error rather than panicking, so it is
// safe to use with application supplied shader source that may fail to compile.
func (p *painter) createProgramFromSource(shaderName string, vertexSrc, fragmentSrc []byte) (Program, error) {
	vertShader, err := p.compileShader(string(vertexSrc), vertexShader)
	if err != nil {
		return noProgram, fmt.Errorf("OpenGL program %q: %w", shaderName, err)
	}
	defer p.ctx.DeleteShader(vertShader)

	fragShader, err := p.compileShader(string(fragmentSrc), fragmentShader)
	if err != nil {
		return noProgram, fmt.Errorf("OpenGL program %q: %w", shaderName, err)
	}
	defer p.ctx.DeleteShader(fragShader)

	prog := p.ctx.CreateProgram()
	programValid := false
	defer func() {
		if !programValid {
			p.ctx.DeleteProgram(prog)
		}
	}()

	p.ctx.AttachShader(prog, vertShader)
	p.ctx.AttachShader(prog, fragShader)
	p.ctx.LinkProgram(prog)

	info := p.ctx.GetProgramInfoLog(prog)
	if p.ctx.GetProgrami(prog, linkStatus) == glFalse {
		return noProgram, fmt.Errorf("failed to link OpenGL program %q:\n%s", shaderName, info)
	}

	// The info is probably a null terminated string.
	// An empty info has been seen as "\x00" or "\x00\x00".
	if len(info) > 0 && info != "\x00" && info != "\x00\x00" {
		fmt.Printf("OpenGL program linking output:\n%s\n", info)
	}

	if glErr := p.ctx.GetError(); glErr != 0 {
		return noProgram, fmt.Errorf("failed to link OpenGL program %q; error code: %x", shaderName, glErr)
	}

	p.ctx.UseProgram(prog)
	programValid = true

	return prog, nil
}

func (p *painter) logError() {
	logGLError(p.ctx.GetError)
}
