package setup

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"time"
)

// startCheckTimeout bounds the check made while the receiver starts.
const startCheckTimeout = 30 * time.Second

// Offer is the check made when the receiver starts. It says nothing when all
// that is required is present. Without a terminal (a service, redirected
// input) it logs one line through logf and never asks. With one, it shows the
// report and offers the installation; Enter means no. It never stops the
// receiver from starting.
func Offer(ctx context.Context, o Options, logf func(string, ...any)) {
	var buf bytes.Buffer
	quiet := o
	quiet.Out, quiet.Err, quiet.In, quiet.Interactive = &buf, &buf, nil, false
	checkCtx, cancel := context.WithTimeout(ctx, startCheckTimeout)
	defer cancel()
	complete, err := Check(checkCtx, quiet)
	switch {
	case err != nil:
		logf("the dependency check could not run: %v", err)
	case complete:
	case !o.Interactive:
		logf("WARNING: something the receiver needs is missing; run 'fd-airband setup -check' for the list")
	default:
		_, _ = o.Out.Write(buf.Bytes())
		in := bufio.NewReader(o.In)
		if !Confirm(ctx, in, o.Out, "\n"+NewStyle(o.Out).Yellow("Something required is missing.")+" Run the setup now?") {
			st := NewStyle(o.Out)
			fmt.Fprintln(o.Out, st.Yellow("Starting without it.")+" Later, run: "+st.Cyan("fd-airband setup"))
			return
		}
		next := o
		// The same reader: it may already hold the next answers.
		next.In = in
		if o.System.OS == "linux" {
			next.In = o.In // the scripts need the terminal itself
		}
		if _, err := Install(ctx, next); err != nil {
			logf("setup failed: %v", err)
		}
	}
}
