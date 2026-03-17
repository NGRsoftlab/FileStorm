package main

import (
	"fmt"
	"log"
	"net/http"
)

func main() {
	http.HandleFunc("/test", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "Server is working!")
	})

	log.Println("Test server starting on :8080")
	log.Fatal(http.ListenAndServe(":8080", nil))
}
