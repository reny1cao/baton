package client

// Desk is what the app in the menu bar or beside the clock has to know. The words
// come from the hub, in the reader's language, and so does the page it shows.
type Desk struct {
	Mark  string     `json:"mark"`  // of all of this, to ask only for something else
	Count int        `json:"count"` // how many messages are for this person, and not seen
	Rings []DeskRing `json:"rings"` // those of them that make a sound
}
type DeskRing struct {
	ID      string   `json:"id"` // of the message
	Talk    string   `json:"talk"`
	Title   string   `json:"title"`
	Body    string   `json:"body"`
	Options []string `json:"options,omitempty"` // what a stopped AI offers to choose from
}
