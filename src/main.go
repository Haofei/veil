package main

import "os"

var mainExit = os.Exit

func main() {
	mainExit(defaultApp.run(os.Args))
}
