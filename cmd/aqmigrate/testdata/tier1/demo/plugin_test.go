package demo

import "testing"

// TestPlugStart 夹具里的测试函数：迁移时它不该被拷进 Tier-3 目录。
func TestPlugStart(t *testing.T) {
	var p plug
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
}
