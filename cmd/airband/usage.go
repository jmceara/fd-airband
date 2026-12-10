package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/jmceara/fd-airband/version"
)

// usage prints the help of the program: the commands, then the options of the start command. Every command also has
// its own -h.
func usage(w io.Writer, fs *flag.FlagSet) {
	fmt.Fprintf(w, `FD Airband %s: listens to aeronautical voice channels and serves its own web interface.

Usage:
  airband [options]             start the receiver and its web interface (the default command)
  airband setup [-check] [-dry-run] [-with list] [-config file]
                                check this computer and offer to install what is missing (libraries, USB driver);
                                -check only reports, -dry-run shows every step and changes nothing
  airband doctor [-v] [-json] [-config file] [-lib path]
                                no dongle found? explains why: library, USB driver (WinUSB on Windows), access
                                rules; reads only and changes nothing (airband -check is the same)

Options of the start command:
`, version.String())
	fs.PrintDefaults()
	fmt.Fprint(w, `
Run "airband setup -h" or "airband doctor -h" for the options of those commands.
`)
}
