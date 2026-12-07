// Command semos-sync-sign runs on the build machine: it makes the driver's release key pair
// (keygen) and signs a folder of driver builds (sign DIR). The private key stays in
// ~/.config/semos-sync-release/ (openspec cloud-file-driver, design 20).
package main

import (
	"fmt"
	"os"

	"github.com/chendingplano/deepdoc/server/syncdriver/update"
)

func main() {
	if len(os.Args) < 2 || (os.Args[1] == "sign" && len(os.Args) != 3) {
		fmt.Fprintln(os.Stderr, "usage: semos-sync-sign keygen | sign DIR (MID-20261207-15)")
		os.Exit(2)
	}
	dir, err := update.KeyDir()
	if err != nil {
		fail(err)
	}
	switch os.Args[1] {
	case "keygen":
		pub, err := update.Keygen(dir)
		if err != nil {
			fail(err)
		}
		fmt.Println(pub)
	case "sign":
		priv, err := update.LoadPrivate(dir)
		if err != nil {
			fail(err)
		}
		names, err := update.Sign(os.Args[2], priv)
		if err != nil {
			fail(err)
		}
		for _, n := range names {
			fmt.Println("signed", n)
		}
	default:
		fmt.Fprintln(os.Stderr, "usage: semos-sync-sign keygen | sign DIR (MID-20261207-42)")
		os.Exit(2)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
