// Package assets 把仓库 schema/ 的同步副本嵌进程序，交给内核作为内置资产（B.06-R4，P.09 K424）。
package assets

import (
	"embed"
	"io/fs"
)

//go:embed all:schema
var embedded embed.FS

// FS 的根是仓库的 schema/ 目录；复制进本包的 schema/ 资产由构建前的资产同步步骤生成。
var FS = mustSchemaFS()

func mustSchemaFS() fs.FS {
	f, err := fs.Sub(embedded, "schema")
	if err != nil {
		panic(err)
	}
	return f
}
