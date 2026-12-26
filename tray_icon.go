package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
)

// makeTemplateTrayIcon 使用 8x8 超采样 SDF 渲染 36x36（18x18pt @2x Retina）单色模板 PNG，
// 还原 Keymote 圆润超椭圆底座、圆形触控旋钮凹槽、12 点指示灯与五柱波形图标。
func makeTemplateTrayIcon() []byte {
	// Step 1: 初始化 36x36 透明画布与 8x8 超采样步长参数。
	const (
		size = 36
		ss   = 8
	)
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	invSS := 1.0 / float64(ss)
	invTotal := 1.0 / float64(ss*ss)

	// Step 2: 逐像素计算超采样覆盖率并写入纯黑单色模板像素。
	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			cov := 0.0
			for sy := 0; sy < ss; sy++ {
				y := float64(py) + (float64(sy)+0.5)*invSS
				for sx := 0; sx < ss; sx++ {
					x := float64(px) + (float64(sx)+0.5)*invSS
					if evalTrayDialIconSDF(x, y) <= 0 {
						cov++
					}
				}
			}
			a := uint8(math.Round(255.0 * cov * invTotal))
			if a > 0 {
				img.SetNRGBA(px, py, color.NRGBA{R: 0, G: 0, B: 0, A: a})
			}
		}
	}

	// Step 3: 编码为 PNG 字节流供 macOS NSStatusItem 模板渲染。
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// evalTrayDialIconSDF 计算给定采样点到 Keymote 旋钮波形模板图标的组合有向距离。
func evalTrayDialIconSDF(x, y float64) float64 {
	// Step 1: 构建超椭圆外框并减去中心圆形旋钮凹槽形成镂空底座。
	sq := sdTraySquircle(x, y, 18.0, 18.0, 16.0)
	hole := math.Hypot(x-18.0, y-18.0) - 13.2
	shell := math.Max(sq, -hole)

	// Step 2: 叠加 12 点指示圆点与五根像素对齐的对称胶囊波形柱。
	inner := math.Hypot(x-18.0, y-9.0) - 1.45
	inner = math.Min(inner, sdTrayCapsuleV(x, y, 10.0, 20.0, 1.0, 3.0))
	inner = math.Min(inner, sdTrayCapsuleV(x, y, 14.0, 20.0, 1.0, 5.0))
	inner = math.Min(inner, sdTrayCapsuleV(x, y, 18.0, 20.0, 1.0, 7.0))
	inner = math.Min(inner, sdTrayCapsuleV(x, y, 22.0, 20.0, 1.0, 5.0))
	inner = math.Min(inner, sdTrayCapsuleV(x, y, 26.0, 20.0, 1.0, 3.0))
	return math.Min(shell, inner)
}

// sdTraySquircle 计算 n=5 连续超椭圆（Apple HIG squircle）的近似欧氏有向距离。
func sdTraySquircle(x, y, cx, cy, half float64) float64 {
	// Step 1: 归一化相对坐标并处理中心奇点与五次幂等值面半径。
	dx := math.Abs(x-cx) / half
	dy := math.Abs(y-cy) / half
	if dx == 0 && dy == 0 {
		return -half
	}
	dx2 := dx * dx
	dx4 := dx2 * dx2
	dx5 := dx4 * dx
	dy2 := dy * dy
	dy4 := dy2 * dy2
	dy5 := dy4 * dy
	val := math.Pow(dx5+dy5, 0.2)
	if val < 1e-6 {
		return -half
	}

	// Step 2: 通过梯度幅值将代数距离归一化为近似欧氏距离。
	val2 := val * val
	grad := math.Hypot(dx4, dy4) / (half * val2 * val2)
	if grad < 1e-6 {
		return (val - 1.0) * half
	}
	return (val - 1.0) / grad
}

// sdTrayCapsuleV 计算竖直方向圆头胶囊柱体的精确有向距离。
func sdTrayCapsuleV(x, y, cx, cy, hw, hh float64) float64 {
	dx := math.Abs(x - cx)
	dy := math.Abs(y-cy) - (hh - hw)
	if dy < 0 {
		dy = 0
	}
	return math.Hypot(dx, dy) - hw
}
