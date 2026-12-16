package main

import (
	"fmt"
	"kube-guard/routes"
	"net/http"
)

func main() {
	mux := http.DefaultServeMux
	mux.HandleFunc("/", routes.HealthCheck)

	if err := http.ListenAndServe(":3000", mux); err != nil {
		fmt.Println("Error in running the app", err)
	}
	fmt.Println("kube guard is running...")
}
