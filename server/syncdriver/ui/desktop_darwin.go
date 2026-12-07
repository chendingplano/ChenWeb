//go:build cgo && darwin

package ui

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>
#include <stdlib.h>

// addItem adds a menu item that sends action to whichever control has the focus.
static void addItem(NSMenu *menu, const char *title, SEL action, NSString *key, NSEventModifierFlags mods) {
	NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:[NSString stringWithUTF8String:title] action:action keyEquivalent:key];
	[item setKeyEquivalentModifierMask:mods];
	[menu addItem:item];
}

// semosEditMenu gives the app a main menu with an Edit menu. macOS sends Command-V and the other
// editing keys through the main menu, so without one the web-view window cannot paste.
static void semosEditMenu(const char *edit, const char *undo, const char *redo, const char *cut,
		const char *copy, const char *paste, const char *selectAll, const char *close) {
	NSApplication *app = [NSApplication sharedApplication];
	if ([app mainMenu] != nil && [[app mainMenu] numberOfItems] > 0) {
		return;
	}
	NSMenu *bar = [[NSMenu alloc] init];
	NSMenuItem *appItem = [[NSMenuItem alloc] init];
	NSMenu *appMenu = [[NSMenu alloc] init];
	addItem(appMenu, close, @selector(performClose:), @"w", NSEventModifierFlagCommand);
	[appItem setSubmenu:appMenu];
	[bar addItem:appItem];

	NSString *editTitle = [NSString stringWithUTF8String:edit];
	NSMenuItem *editItem = [[NSMenuItem alloc] initWithTitle:editTitle action:nil keyEquivalent:@""];
	NSMenu *editMenu = [[NSMenu alloc] initWithTitle:editTitle];
	addItem(editMenu, undo, @selector(undo:), @"z", NSEventModifierFlagCommand);
	addItem(editMenu, redo, @selector(redo:), @"z", NSEventModifierFlagCommand | NSEventModifierFlagShift);
	[editMenu addItem:[NSMenuItem separatorItem]];
	addItem(editMenu, cut, @selector(cut:), @"x", NSEventModifierFlagCommand);
	addItem(editMenu, copy, @selector(copy:), @"c", NSEventModifierFlagCommand);
	addItem(editMenu, paste, @selector(paste:), @"v", NSEventModifierFlagCommand);
	addItem(editMenu, selectAll, @selector(selectAll:), @"a", NSEventModifierFlagCommand);
	[editItem setSubmenu:editMenu];
	[bar addItem:editItem];
	[app setMainMenu:bar];
}
*/
import "C"

import "unsafe"

// addEditMenu installs the Edit menu (cut, copy, paste, select all, undo, redo) and Command-W.
// It must run on the main thread.
func addEditMenu() {
	lang := Lang()
	keys := []string{"menu_edit", "menu_undo", "menu_redo", "menu_cut", "menu_copy", "menu_paste", "menu_select_all", "menu_close"}
	cs := make([]*C.char, len(keys))
	for i, k := range keys {
		cs[i] = C.CString(T(lang, k))
		defer C.free(unsafe.Pointer(cs[i]))
	}
	C.semosEditMenu(cs[0], cs[1], cs[2], cs[3], cs[4], cs[5], cs[6], cs[7])
}
