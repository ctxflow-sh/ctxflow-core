package other

import "ctxflow/internal/projects"

func pure() { _ = projects.Exported } // want `rules\*.go is pure: it may not use Exported \(declared in service.go\)`
