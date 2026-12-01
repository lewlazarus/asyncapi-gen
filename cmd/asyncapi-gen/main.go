// Command asyncapi-gen generates AsyncAPI 3.0.0 documents from annotated Go code.
package main

import (
	"os"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
