package web

import (
	owner "github.com/AviaryDevs/solovey-backend/http/frontend"
	"io/fs"
)

func validateFrontend(bundle fs.FS) error { return owner.Validate(bundle) }
