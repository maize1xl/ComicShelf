package main

import (
	"comicshelf/internal/scanner"
	"errors"
	"fmt"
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

func directoryIssue(err error, stage string) string {
	detail := scanAccessNote(err)
	if errors.Is(err, os.ErrPermission) {
		detail = "权限不足，请检查共享文件夹 ACL、父目录执行权限和目标目录读取权限"
	}
	if os.Getuid() >= 0 {
		return fmt.Sprintf("%s失败（UID %d / GID %d）%s", stage, os.Getuid(), os.Getgid(), detail)
	}
	return stage + "失败，" + detail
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
		if err != nil {
			fail(c, 403, directoryIssue(err, "遍历父目录"))
			return
		}
		if resolved != dir {
			fail(c, 403, "目录不可用或属于链接，请选择其他目录")
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			fail(c, 403, directoryIssue(err, "列出目录"))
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
