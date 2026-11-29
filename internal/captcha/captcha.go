// Package captcha 实现服务端滑块拼图验证。
//
// 服务端生成一张随机背景图，在随机位置挖出拼图缺口，并保存正确位置。
// 前端只负责拖动滑块，最终位置提交到 /api/v1/auth/captcha/verify 由服务端校验；
// 校验通过后签发一次性 token，登录接口消费该 token。这样即使直接抓登录接口，
// 没有完成滑块验证也无法测试密码。
package captcha

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	mrand "math/rand"
	"sync"
	"time"
)

const (
	// Width / Height 是验证码背景尺寸。
	Width  = 320
	Height = 160
	// PieceSize 是拼图块的边长。
	PieceSize = 48
	// 容差允许用户拖动时相差几个像素。
	tolerance = 6
	// 挑战与 token 的有效期。
	challengeTTL = 2 * time.Minute
	tokenTTL     = 2 * time.Minute
)

// ChallengeView 是返回给前端的验证码数据。
type ChallengeView struct {
	ID         string `json:"id"`
	Background string `json:"background"`
	Piece      string `json:"piece"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	PieceSize  int    `json:"pieceSize"`
	PieceY     int    `json:"pieceY"`
	ExpiresIn  int    `json:"expiresIn"`
}

type challenge struct {
	targetX int
	targetY int
	expires time.Time
}

// Store 保存短时挑战与已通过的 token。应用是单机进程，使用内存即可。
type Store struct {
	mu         sync.Mutex
	challenges map[string]*challenge
	tokens     map[string]time.Time
}

func NewStore() *Store {
	return &Store{
		challenges: map[string]*challenge{},
		tokens:     map[string]time.Time{},
	}
}

// NewChallenge 生成一张新图，并返回正确位置的 X 坐标供 HTTP 层在测试模式下使用。
func (s *Store) NewChallenge() (ChallengeView, int, error) {
	rng := mrand.New(mrand.NewSource(cryptoSeed()))
	background := newBackground(rng)
	size := PieceSize
	maxX := Width - size - 12
	if maxX <= size+12 {
		maxX = size + 13
	}
	targetX := size + 12 + rng.Intn(maxX-size-12)
	targetY := 12 + rng.Intn(Height-size-24)
	if targetY < 0 {
		targetY = 0
	}

	// 先从原图抠出拼图块，再在背景上挖缺口；否则拼图块会带上暗色。
	piece := extractPiece(background, targetX, targetY, size)
	extractPieceBorder(piece, size)
	carveGap(background, targetX, targetY, size)

	backgroundURL, err := pngDataURL(background)
	if err != nil {
		return ChallengeView{}, 0, err
	}
	pieceURL, err := pngDataURL(piece)
	if err != nil {
		return ChallengeView{}, 0, err
	}

	id := randomHex(16)
	now := time.Now()
	s.mu.Lock()
	s.cleanupLocked(now)
	s.challenges[id] = &challenge{targetX: targetX, targetY: targetY, expires: now.Add(challengeTTL)}
	s.mu.Unlock()

	return ChallengeView{
		ID:         id,
		Background: backgroundURL,
		Piece:      pieceURL,
		Width:      Width,
		Height:     Height,
		PieceSize:  size,
		PieceY:     targetY,
		ExpiresIn:  int(challengeTTL / time.Second),
	}, targetX, nil
}

// Verify 校验滑块位置。无论成功失败，挑战都只能使用一次，避免暴力尝试。
func (s *Store) Verify(id string, offset int) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.cleanupLocked(now)

	item, ok := s.challenges[id]
	if !ok || now.After(item.expires) {
		delete(s.challenges, id)
		return "", errors.New("验证已过期，请刷新后重试")
	}
	delete(s.challenges, id)
	if abs(offset-item.targetX) > tolerance {
		return "", errors.New("滑块位置不正确，请重试")
	}

	token := randomHex(24)
	s.tokens[token] = now.Add(tokenTTL)
	return token, nil
}

// ConsumeToken 一次性消费滑块通过后签发的 token。
func (s *Store) ConsumeToken(token string) bool {
	if token == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.cleanupLocked(now)
	expires, ok := s.tokens[token]
	if !ok {
		return false
	}
	delete(s.tokens, token)
	return now.Before(expires)
}

func (s *Store) cleanupLocked(now time.Time) {
	for id, item := range s.challenges {
		if now.After(item.expires) {
			delete(s.challenges, id)
		}
	}
	for token, expires := range s.tokens {
		if now.After(expires) {
			delete(s.tokens, token)
		}
	}
}

func abs(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

func cryptoSeed() int64 {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return time.Now().UnixNano()
	}
	var value int64
	for _, b := range buf {
		value = value<<8 | int64(b)
	}
	return value
}

func randomHex(size int) string {
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		return hex.EncodeToString([]byte(time.Now().String()))
	}
	return hex.EncodeToString(buf)
}

var palettes = [][2]color.RGBA{
	{{59, 130, 246, 255}, {14, 116, 144, 255}},
	{{139, 92, 246, 255}, {30, 64, 175, 255}},
	{{16, 185, 129, 255}, {15, 118, 110, 255}},
	{{245, 158, 11, 255}, {180, 83, 9, 255}},
	{{236, 72, 153, 255}, {131, 24, 67, 255}},
	{{14, 165, 233, 255}, {67, 56, 202, 255}},
}

func newBackground(rng *mrand.Rand) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, Width, Height))
	palette := palettes[rng.Intn(len(palettes))]
	c1 := palette[0]
	c2 := palette[1]
	for y := 0; y < Height; y++ {
		for x := 0; x < Width; x++ {
			t := float64(x)/float64(Width)*0.65 + float64(y)/float64(Height)*0.35
			img.SetRGBA(x, y, mix(c1, c2, t))
		}
	}
	// 叠加半透明圆形、线条和噪声，让背景不容易被模板匹配。
	for i := 0; i < 9; i++ {
		cx := rng.Intn(Width)
		cy := rng.Intn(Height)
		radius := 18 + rng.Intn(48)
		fill := color.RGBA{uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256)), 52}
		drawCircle(img, float64(cx), float64(cy), float64(radius), fill)
	}
	for i := 0; i < 6; i++ {
		x1 := rng.Intn(Width)
		y1 := rng.Intn(Height)
		x2 := rng.Intn(Width)
		y2 := rng.Intn(Height)
		drawLine(img, x1, y1, x2, y2, color.RGBA{255, 255, 255, 24})
	}
	for i := 0; i < 3500; i++ {
		x := rng.Intn(Width)
		y := rng.Intn(Height)
		alpha := uint8(18 + rng.Intn(28))
		fill := color.RGBA{uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256)), alpha}
		blendPixel(img, x, y, fill)
	}
	return img
}

// inPiece 定义拼图块的形状：方形右侧挖掉一个半圆缺口。
func inPiece(x, y, size int) bool {
	if x < 0 || y < 0 || x >= size || y >= size {
		return false
	}
	cx := float64(size)
	cy := float64(size) / 2
	radius := float64(size) * 0.22
	dx := float64(x) - cx
	dy := float64(y) - cy
	if dx*dx+dy*dy < radius*radius {
		return false
	}
	return true
}

func carveGap(img *image.RGBA, x0, y0, size int) {
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if !inPiece(x, y, size) {
				continue
			}
			c := img.RGBAAt(x0+x, y0+y)
			// 暗色缺口，保留少量底色。
			img.SetRGBA(x0+x, y0+y, color.RGBA{
				R: uint8(float64(c.R) * 0.32),
				G: uint8(float64(c.G) * 0.32),
				B: uint8(float64(c.B) * 0.32),
				A: 255,
			})
		}
	}
	// 缺口描边，方便用户对齐。
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if !inPiece(x, y, size) {
				continue
			}
			if !inPiece(x-1, y, size) || !inPiece(x+1, y, size) ||
				!inPiece(x, y-1, size) || !inPiece(x, y+1, size) {
				blendPixel(img, x0+x, y0+y, color.RGBA{255, 255, 255, 110})
			}
		}
	}
}

func extractPiece(img *image.RGBA, x0, y0, size int) *image.RGBA {
	piece := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if inPiece(x, y, size) {
				piece.SetRGBA(x, y, img.RGBAAt(x0+x, y0+y))
			}
		}
	}
	return piece
}

func extractPieceBorder(piece *image.RGBA, size int) {
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if !inPiece(x, y, size) {
				continue
			}
			if !inPiece(x-1, y, size) || !inPiece(x+1, y, size) ||
				!inPiece(x, y-1, size) || !inPiece(x, y+1, size) {
				blendPixel(piece, x, y, color.RGBA{255, 255, 255, 190})
			}
		}
	}
}

func pngDataURL(img image.Image) (string, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

func mix(a, b color.RGBA, t float64) color.RGBA {
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	return color.RGBA{
		R: uint8(float64(a.R)*(1-t) + float64(b.R)*t),
		G: uint8(float64(a.G)*(1-t) + float64(b.G)*t),
		B: uint8(float64(a.B)*(1-t) + float64(b.B)*t),
		A: 255,
	}
}

func blendPixel(img *image.RGBA, x, y int, fill color.RGBA) {
	if x < 0 || y < 0 || x >= img.Bounds().Dx() || y >= img.Bounds().Dy() {
		return
	}
	c := img.RGBAAt(x, y)
	alpha := float64(fill.A) / 255
	img.SetRGBA(x, y, color.RGBA{
		R: uint8(float64(fill.R)*alpha + float64(c.R)*(1-alpha)),
		G: uint8(float64(fill.G)*alpha + float64(c.G)*(1-alpha)),
		B: uint8(float64(fill.B)*alpha + float64(c.B)*(1-alpha)),
		A: 255,
	})
}

func drawCircle(img *image.RGBA, cx, cy, radius float64, fill color.RGBA) {
	minX := int(math.Floor(cx - radius))
	maxX := int(math.Ceil(cx + radius))
	minY := int(math.Floor(cy - radius))
	maxY := int(math.Ceil(cy + radius))
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			dx := float64(x) - cx
			dy := float64(y) - cy
			if dx*dx+dy*dy <= radius*radius {
				blendPixel(img, x, y, fill)
			}
		}
	}
}

func drawLine(img *image.RGBA, x1, y1, x2, y2 int, fill color.RGBA) {
	dx := x2 - x1
	dy := y2 - y1
	steps := int(math.Max(math.Abs(float64(dx)), math.Abs(float64(dy))))
	if steps == 0 {
		blendPixel(img, x1, y1, fill)
		return
	}
	for i := 0; i <= steps; i++ {
		x := x1 + dx*i/steps
		y := y1 + dy*i/steps
		blendPixel(img, x, y, fill)
	}
}
