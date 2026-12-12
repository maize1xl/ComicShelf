package comicshelf

import "embed"

//go:embed migrations/*.sql web/dist
var Assets embed.FS
