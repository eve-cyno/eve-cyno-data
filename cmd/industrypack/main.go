// Command industrypack builds the embedded industry data pack from the SDE
// SQLite file. The builder lives in internal/industrypack.
package main

import (
	"flag"
	"fmt"
	"os"

	"eve-cyno.dev/go/data/internal/industrypack"
)

func main() {
	sdePath := flag.String("sde", "", "path to sde.sqlite")
	out := flag.String("out", "", "output pack.json.gz")
	names := flag.Bool("names", true, "keep type names")
	version := flag.String("version", "", "SDE build label (default: contents of <sde>.build)")
	flag.Parse()
	if *sdePath == "" || *out == "" {
		fmt.Fprintln(os.Stderr, "usage: industrypack -sde sde.sqlite -out pack.json.gz [-names=false] [-version build]")
		os.Exit(2)
	}
	summary, err := industrypack.Run(*sdePath, *out, *names, *version)
	if err != nil {
		fmt.Fprintln(os.Stderr, "industrypack:", err)
		os.Exit(1)
	}
	fmt.Println(summary)
}
