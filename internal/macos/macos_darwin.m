#import <Cocoa/Cocoa.h>
#include "_cgo_export.h"

@interface MRHandler : NSObject
@end

@implementation MRHandler

- (void)install {
	NSAppleEventManager *m = [NSAppleEventManager sharedAppleEventManager];
	[m setEventHandler:self
	       andSelector:@selector(getURL:withReply:)
	     forEventClass:kInternetEventClass
	        andEventID:kAEGetURL];
	// Registering for http also claims public.html, so opened .html files
	// arrive here too.
	[m setEventHandler:self
	       andSelector:@selector(openDocuments:withReply:)
	     forEventClass:kCoreEventClass
	        andEventID:kAEOpenDocuments];
}

// AppKit installs its own handlers during launch; re-registering here, as
// Apple recommends, makes sure ours win.
- (void)willFinishLaunching:(NSNotification *)n {
	[self install];
}

- (void)getURL:(NSAppleEventDescriptor *)event withReply:(NSAppleEventDescriptor *)reply {
	NSString *s = [[event paramDescriptorForKeyword:keyDirectObject] stringValue];
	if (s) goHandleURL((char *)s.UTF8String);
}

- (void)openDocuments:(NSAppleEventDescriptor *)event withReply:(NSAppleEventDescriptor *)reply {
	NSAppleEventDescriptor *list = [event paramDescriptorForKeyword:keyDirectObject];
	NSInteger n = list.numberOfItems;
	for (NSInteger i = 1; i <= n; i++) {
		NSAppleEventDescriptor *d = [[list descriptorAtIndex:i] coerceToDescriptorType:typeFileURL];
		NSString *s = [[NSString alloc] initWithData:d.data encoding:NSUTF8StringEncoding];
		if (s) goHandleURL((char *)s.UTF8String);
	}
}

@end

static MRHandler *handler;

void mrRegisterHandlers(void) {
	handler = [MRHandler new];
	[handler install];
	[[NSNotificationCenter defaultCenter] addObserver:handler
	                                         selector:@selector(willFinishLaunching:)
	                                             name:NSApplicationWillFinishLaunchingNotification
	                                           object:nil];
}

bool mrIsDefaultBrowser(void) {
	NSString *me = [[NSBundle mainBundle] bundleIdentifier];
	if (!me) return false;
	NSURL *app = [[NSWorkspace sharedWorkspace] URLForApplicationToOpenURL:[NSURL URLWithString:@"https://example.com"]];
	return app && [[[NSBundle bundleWithURL:app] bundleIdentifier] isEqualToString:me];
}

bool mrSetDefaultBrowser(void) {
	NSBundle *b = [NSBundle mainBundle];
	if (!b.bundleIdentifier) return false;
	for (NSString *scheme in @[ @"http", @"https" ]) {
		[[NSWorkspace sharedWorkspace] setDefaultApplicationAtURL:b.bundleURL
		                                     toOpenURLsWithScheme:scheme
		                                        completionHandler:^(NSError *err) {
			                                        if (err) NSLog(@"mailroom: set default for %@: %@", scheme, err);
		                                        }];
	}
	return true;
}

void mrAlert(const char *title, const char *text) {
	NSString *t = [NSString stringWithUTF8String:title];
	NSString *x = [NSString stringWithUTF8String:text];
	dispatch_sync(dispatch_get_main_queue(), ^{
		// A menubar app isn't frontmost, so the alert would open behind
		// other windows without this.
		[NSApp activateIgnoringOtherApps:YES];
		NSAlert *a = [NSAlert new];
		a.messageText = t;
		a.informativeText = x;
		[a addButtonWithTitle:@"OK"];
		[a runModal];
	});
}
