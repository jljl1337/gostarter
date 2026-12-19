package main

import (
	"flag"

	"github.com/jljl1337/gostarter/example/full/internal/server"
)

func main() {
	envFile := flag.String("env", ".env", "Path to the .env file")
	flag.Parse()

	server, err := server.NewServer(*envFile)
	if err != nil {
		panic(err)
	}

	err = server.Start()
	if err != nil {
		panic(err)
	}
}
