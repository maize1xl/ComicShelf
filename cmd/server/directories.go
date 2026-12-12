package main

import (
	"comicshelf/internal/scanner"
	"github.com/gin-gonic/gin"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type folder struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func directories(c *gin.Context) {
	roots, e := serverRoots()
	if failed(c, e) {
		return
	}
	dir := c.Query("path")
	parent := ""
	children := []folder{}
	selectable := false
	if dir == "" && len(roots) == 1 && roots[0] == "/" {
		dir = "/"
	}
	if dir == "" {
		for _, root := range roots {
			children = append(children, folder{root, root})
		}
	} else {
		if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || !slices.Contains(roots, filepath.VolumeName(dir)+string(filepath.Separator)) {
			fail(c, 400, "请选择服务器上的有效目录")
			return
		}
		resolved, err := filepath.EvalSymlinks(dir)
		if err != nil || resolved != dir {
			fail(c, 403, "目录不可用或属于链接，请选择其他目录")
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			fail(c, 403, "无法读取目录，请检查服务账号权限或挂载状态")
			return
		}
		if up := filepath.Dir(dir); up != dir {
			parent = up
			selectable = true
		}
		for _, item := range entries {
			n := item.Name()
			if !item.IsDir() || item.Type()&os.ModeSymlink != 0 || strings.HasPrefix(n, ".") || strings.HasPrefix(n, "$") || strings.EqualFold(n, "System Volume Information") {
				continue
			}
			children = append(children, folder{n, filepath.Join(dir, n)})
		}
		slices.SortFunc(children, func(a, b folder) int { return scanner.Natural(a.Name, b.Name) })
	}
	c.JSON(200, gin.H{"path": dir, "parent": parent, "selectable": selectable, "children": children})
}
