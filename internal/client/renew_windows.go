package client

func become(string, []string, []string) error { return errNoTakeover }

// Windows cannot tell without taking it, see fill.
var untilInput func() bool
