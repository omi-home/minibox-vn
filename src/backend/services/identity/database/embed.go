// Package database nhúng script migration của service identity.
package database

import "embed"

// Scripts chứa thư mục scripts/ (migrations/, pre-deployment/, post-deployment/);
// truyền fs.Sub(Scripts, "scripts") cho migrate.Run.
//
//go:embed scripts
var Scripts embed.FS
