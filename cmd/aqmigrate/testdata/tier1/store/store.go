// Package store 夹具：被主包 import 的兄弟包。合并进一个目录后，它的类型与方法就是
// 主包的顶层符号。
package store

import "github.com/Tonyjh07/Aquarius/pluginapi"

// Store 落盘句柄。
type Store struct {
	dir string
}

// Open 打开一个目录。
func Open(dir string) *Store { return &Store{dir: dir} }

// Put 写一条。
func (s *Store) Put(key, value string) error { return nil }

// Result 一个空结果，供主包的工具面返回。
func Result() pluginapi.ToolResult { return pluginapi.ToolResult{} }
