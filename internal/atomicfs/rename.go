// Package atomicfs 封装跨平台原子文件操作（如不覆盖式改名）。
package atomicfs

// RenameNoReplace 是不覆盖式原子改名的统一入口。
// 调用方（CUE 补标签/分轨、歌词改名）在目标已存在时必须收到 os.ErrExist，
// 不能退回 os.Rename：Windows/Unix 的覆盖式 rename 会静默吃掉同名文件。
