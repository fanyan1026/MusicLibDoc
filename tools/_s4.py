# -*- coding: utf-8 -*-
import io, os, re

os.chdir(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))  # noqa


def rd(p):
    return io.open(p, encoding="utf-8").read()


def wr(p, s):
    io.open(p, "w", encoding="utf-8", newline="\n").write(s)


# 1. 删除已无意义的「首次备份不被覆盖」测试（备份体系整体退役）
p = "internal/store/config_220_test.go"
s = rd(p)
start = s.index("func TestBackupFileKeepsFirstBackup(t *testing.T) {")
# 找到函数结束：从 start 起匹配大括号
i = s.index("{", start)
depth = 0
for j in range(i, len(s)):
    if s[j] == "{":
        depth += 1
    elif s[j] == "}":
        depth -= 1
        if depth == 0:
            end = j + 1
            break
s = s[:start] + s[end:]
wr(p, s)

# 2. 测试调用去掉 backup 实参
for p in [
    "internal/fix/fix_actions_test.go",
    "internal/fix/preview_rename_test.go",
    "cmd/musiclibdoc/fix_rename_lrc_test.go",
]:
    s = rd(p)
    s = re.sub(r"(ActAdoptLrc\(\S+?, \S+?, \w+), \"\"\)", r"\1)", s)
    s = re.sub(r"(ActRenameLrc\(\S+?, \S+?, \w+), \"\"\)", r"\1)", s)
    s = re.sub(r"(ActRenameLrc\(\S+?, \S+?, \w+), backup\)", r"\1)", s)
    s = re.sub(r"(ActRenameAudio\(\S+?, \S+?, \w+), backup\)", r"\1)", s)
    wr(p, s)

print("ok")
