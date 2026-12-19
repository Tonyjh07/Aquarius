//go:build windows && race

package computerwin

// raceInstrumented 标记测试构建启用了竞态检测，计时断言按放宽口径处理。
const raceInstrumented = true
