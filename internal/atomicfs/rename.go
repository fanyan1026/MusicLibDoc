// Package atomicfs 封装跨平台文件系统原语：不覆盖式改名、目录身份识别与遍历去重。
package atomicfs

// RenameNoReplace 是不覆盖式原子改名的统一入口。
// 调用方（CUE 补标签/分轨、歌词改名）在目标已存在时必须收到 os.ErrExist，
// 不能退回 os.Rename：Windows/Unix 的覆盖式 rename 会静默吃掉同名文件。
