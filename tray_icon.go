package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
)

// makeTemplateTrayIcon 渲染 36x36（2x Retina）单色模板 PNG，还原竖条形 CNC 铝合金 AU05 轮廓。
func makeTemplateTrayIcon() []byte {
	// Step 1: 初始化 36x36 透明画布与纯黑模板前景色。
	const size = 36
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	ink := color.NRGBA{R: 0, G: 0, B: 0, A: 255}

	// Step 2: 依次绘制竖条外框、顶部麦克风格栅、旋钮圆环与三枚纵向键帽。
	drawTrayChassis(img, ink)
	drawTrayKnob(img, ink)
	drawTrayKeys(img, ink)

	// Step 3: 编码为 PNG 字节流供 macOS NSStatusItem 模板渲染。
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// fillTrayRect 在指定闭区间像素矩形内填充单色模板墨迹并执行边界保护。
func fillTrayRect(img *image.NRGBA, ink color.NRGBA, x0, y0, x1, y1 int) {
	// Step 1: 遍历目标矩形并忽略越界坐标，写入像素颜色。
	b := img.Bounds()
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			if x >= b.Min.X && x < b.Max.X && y >= b.Min.Y && y < b.Max.Y {
				img.SetNRGBA(x, y, ink)
			}
		}
	}
}

// drawTrayChassis 绘制 AU05 竖直外框圆角边框及顶部 3 枚麦克风开孔刻度。
func drawTrayChassis(img *image.NRGBA, ink color.NRGBA) {
	// Step 1: 绘制 2px 线宽竖直机身四边与四个圆角像素。
	fillTrayRect(img, ink, 12, 2, 23, 3)
	fillTrayRect(img, ink, 12, 32, 23, 33)
	fillTrayRect(img, ink, 10, 4, 11, 31)
	fillTrayRect(img, ink, 24, 4, 25, 31)
	fillTrayRect(img, ink, 11, 3, 11, 3)
	fillTrayRect(img, ink, 24, 3, 24, 3)
	fillTrayRect(img, ink, 11, 32, 11, 32)
	fillTrayRect(img, ink, 24, 32, 24, 32)

	// Step 2: 绘制顶部麦克风开孔格栅刻度。
	fillTrayRect(img, ink, 14, 6, 14, 7)
	fillTrayRect(img, ink, 17, 6, 18, 7)
	fillTrayRect(img, ink, 21, 6, 21, 7)
}

// drawTrayKnob 在机身中上部绘制 AU05 圆形无极旋钮轮廓环。
func drawTrayKnob(img *image.NRGBA, ink color.NRGBA) {
	// Step 1: 以 (17.5, 13.5) 为圆心按环形距离阈值绘制旋钮外圈。
	for y := 9; y <= 18; y++ {
		for x := 13; x <= 22; x++ {
			dx := float64(x) - 17.5
			dy := float64(y) - 13.5
			distSq := dx*dx + dy*dy
			if distSq >= 6.0 && distSq <= 19.0 {
				img.SetNRGBA(x, y, ink)
			}
		}
	}
}

// drawTrayKeys 在机身下半部绘制纵向堆叠的 3 枚矮轴方形键帽。
func drawTrayKeys(img *image.NRGBA, ink color.NRGBA) {
	// Step 1: 依次填充 K1、K2、K3 键帽色块。
	fillTrayRect(img, ink, 14, 20, 21, 22)
	fillTrayRect(img, ink, 14, 24, 21, 26)
	fillTrayRect(img, ink, 14, 28, 21, 30)
}
