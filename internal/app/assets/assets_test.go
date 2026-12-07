package assets

import (
	"bytes"
	"io/fs"
	"os"
	"path"
	"strings"
	"testing"
)

// skip 判断仓库 schema/ 里不进副本的条目：examples/（测试样例）和 Go 源文件（schema/builtin/messages 的包）。
func skip(p string, dir bool) bool {
	if dir {
		return p == "examples"
	}
	return strings.HasSuffix(p, ".go")
}

func TestAssetsCopyMatchesSource(t *testing.T) {
	src := os.DirFS("../../../schema")
	n := 0
	// 源 → 副本：每个资产文件都在副本里且字节相同。
	err := fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if skip(p, d.IsDir()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		want, err := fs.ReadFile(src, p)
		if err != nil {
			return err
		}
		got, err := fs.ReadFile(FS, p)
		if err != nil {
			t.Errorf("副本缺少 %s：%v", p, err)
			return nil
		}
		if !bytes.Equal(want, got) {
			t.Errorf("副本 %s 与仓库源不一致，请重新同步", p)
		}
		n++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("仓库 schema/ 里没有找到资产文件")
	}

	// 副本 → 源：副本里没有多出的文件，没有 examples/ 和 Go 文件。
	err = fs.WalkDir(FS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(p, "examples") {
			t.Errorf("副本里不应有 examples/：%s", p)
		}
		if d.IsDir() {
			return nil
		}
		if path.Ext(p) == ".go" {
			t.Errorf("副本里不应有 Go 文件：%s", p)
		}
		if _, err := fs.Stat(src, p); err != nil {
			t.Errorf("副本多出了源里没有的文件 %s", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, d := range []string{"builtin/nodedefs", "builtin/types", "builtin/recipes", "builtin/rolecards"} {
		if fi, err := fs.Stat(FS, d); err != nil || !fi.IsDir() {
			t.Errorf("嵌入资产缺少目录 %s", d)
		}
	}
}
