package main

import (
	"log"
	"net/http"
	"os"

	"english-corrector/handlers"

	"github.com/pocketbase/pocketbase"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/hook"
)

func main() {
	app := pocketbase.New()

	// Debug: Print arguments
	log.Printf("os.Args: %v", os.Args)

	// Register hooks before starting the server
	app.OnServe().Bind(&hook.Handler[*core.ServeEvent]{
		Func: func(e *core.ServeEvent) error {
			// CORS middleware for development
			e.Router.BindFunc(func(re *core.RequestEvent) error {
				re.Response.Header().Set("Access-Control-Allow-Origin", "*")
				re.Response.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
				re.Response.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")

				if re.Request.Method == http.MethodOptions {
					return re.NoContent(http.StatusNoContent)
				}

				return re.Next()
			})

			// Custom API routes
			e.Router.POST("/api/analyze", handlers.AnalyzeHandler)

			return e.Next()
		},
	})

	if err := app.Start(); err != nil {
		log.Printf("Error happen")
		log.Fatal(err)
	}
}
