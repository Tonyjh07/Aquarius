//go:build windows && !race

package computerwin

// raceInstrumented 标记测试构建未启用竞态检测，计时断言按正常口径处理。
const raceInstrumented = false
