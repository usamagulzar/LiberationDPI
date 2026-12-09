// Package tray shows the notification-area icon and its menu.
package tray

import "image/color"

// Item is one menu entry.
type Item struct {
	ID        int
	Label     string
	Checked   bool
	Disabled  bool
	Separator bool
	Children  []Item
}

// Handler wires the tray to the app.
type Handler struct {
	Menu    func() []Item // built fresh each time the menu opens
	OnClick func(id int)  // called on a goroutine
	OnOpen  func()        // left-click on the icon
}

// State is what the icon shows.
type State struct {
	Color   color.NRGBA
	Tooltip string
}
