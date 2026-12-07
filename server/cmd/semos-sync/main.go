// Command semos-sync is the Cloud File driver: it keeps a SemOS folder on this computer in step
// with the user's Cloud Files (openspec cloud-file-driver). All logic is in server/syncdriver.
package main

import (
	"os"

	"github.com/chendingplano/deepdoc/server/syncdriver/app"
)

func main() {
	os.Exit(app.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
