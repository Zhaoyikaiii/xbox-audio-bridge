#import <AppKit/AppKit.h>
#import <ServiceManagement/ServiceManagement.h>
#include "menu_darwin.h"

static NSMenuItem *statusLine, *volumeLine, *muteItem, *micItem, *connectItem, *loginItem, *signInItem;

static void showMessage(NSString *text) {
    NSAlert *alert = [[[NSAlert alloc] init] autorelease];
    alert.messageText = @"xboxpipe";
    alert.informativeText = text;
    [NSApp activateIgnoringOtherApps:YES];
    [alert runModal];
}

void xpMessage(const char *text) {
    @autoreleasepool {
        NSString *message = [NSString stringWithUTF8String:text];
        dispatch_async(dispatch_get_main_queue(), ^{ showMessage(message); });
    }
}

void xpRefresh(const char *status, int volume, int muted, int mic, int canConnect, int canSignIn) {
    statusLine.title = [NSString stringWithUTF8String:status];
    volumeLine.title = [NSString stringWithFormat:@"音量 %d%%",volume];
    muteItem.state = muted ? NSControlStateValueOn : NSControlStateValueOff;
    micItem.state = mic ? NSControlStateValueOn : NSControlStateValueOff;
    connectItem.enabled = canConnect;
    connectItem.title = canSignIn ? @"连接 Xbox（可能唤醒主机）" : @"重新连接 Xbox";
    signInItem.enabled = canSignIn;
}

@interface XPMenu : NSObject <NSMenuDelegate>
@end

@implementation XPMenu
- (void)menuNeedsUpdate:(NSMenu *)menu {
    xpUpdate();
    SMAppServiceStatus status = SMAppService.mainAppService.status;
    loginItem.state = status == SMAppServiceStatusEnabled ? NSControlStateValueOn : NSControlStateValueOff;
    loginItem.title = status == SMAppServiceStatusRequiresApproval ?
        @"登录时自动启动（需系统批准…）" : @"登录时自动启动";
}

- (void)toggleLogin:(id)sender {
    SMAppService *service = SMAppService.mainAppService;
    if (service.status == SMAppServiceStatusRequiresApproval) {
        [SMAppService openSystemSettingsLoginItems];
        return;
    }
    NSError *error = nil;
    BOOL ok = service.status == SMAppServiceStatusEnabled ?
        [service unregisterAndReturnError:&error] : [service registerAndReturnError:&error];
    if (service.status == SMAppServiceStatusRequiresApproval) {
        [SMAppService openSystemSettingsLoginItems];
    } else if (!ok) {
        showMessage(error.localizedDescription ?: @"请先将 xboxpipe 放入「应用程序」文件夹。");
    }
}

- (void)performCommand:(NSMenuItem *)item { xpAction((int)item.tag); }
- (void)quit:(id)sender { [NSApp stop:nil]; }
@end

static NSMenuItem *addItem(NSMenu *menu, NSString *title, SEL action, NSInteger tag) {
    NSMenuItem *item = [menu addItemWithTitle:title action:action keyEquivalent:@""];
    item.target = menu.delegate;
    item.tag = tag;
    item.enabled = action != NULL;
    return item;
}

void xpRun(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
        NSStatusItem *item = [[NSStatusBar systemStatusBar] statusItemWithLength:NSSquareStatusItemLength];
        NSImage *icon = [[NSWorkspace sharedWorkspace] iconForFile:NSBundle.mainBundle.bundlePath];
        icon.size = NSMakeSize(18,18);
        item.button.image = icon;
        item.button.toolTip = @"xboxpipe";
        NSMenu *menu = [[[NSMenu alloc] init] autorelease];
        XPMenu *delegate = [[XPMenu alloc] init];
        menu.delegate = delegate;
        menu.autoenablesItems = NO;
        statusLine = addItem(menu,@"待连接",NULL,0);
        connectItem = addItem(menu,@"连接 Xbox",@selector(performCommand:),XPConnect);
        signInItem = addItem(menu,@"登录 Microsoft 账号…",@selector(performCommand:),XPSignIn);
        [menu addItem:NSMenuItem.separatorItem];
        volumeLine = addItem(menu,@"音量",NULL,0);
        addItem(menu,@"增大音量",@selector(performCommand:),XPVolumeUp);
        addItem(menu,@"减小音量",@selector(performCommand:),XPVolumeDown);
        muteItem = addItem(menu,@"静音",@selector(performCommand:),XPMute);
        micItem = addItem(menu,@"串流麦克风",@selector(performCommand:),XPMicrophone);
        [menu addItem:NSMenuItem.separatorItem];
        loginItem = addItem(menu,@"登录时自动启动",@selector(toggleLogin:),0);
        addItem(menu,@"退出 xboxpipe",@selector(quit:),0);
        item.menu = menu;
        if ([NSProcessInfo.processInfo.arguments containsObject:@"--check"]) {
            [delegate menuNeedsUpdate:menu];
            if (!item.button.image || ![statusLine.title isEqualToString:@"待连接"] ||
                !connectItem.enabled || loginItem.action != @selector(toggleLogin:)) {
                NSLog(@"Menu bar startup check failed");
                exit(1);
            }
        } else {
            [NSApp run];
        }
        [[NSStatusBar systemStatusBar] removeStatusItem:item];
        [delegate release];
    }
}

void xpStop(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        [NSApp stop:nil];
        [NSApp postEvent:[NSEvent otherEventWithType:NSEventTypeApplicationDefined
            location:NSZeroPoint modifierFlags:0 timestamp:0 windowNumber:0 context:nil
            subtype:0 data1:0 data2:0] atStart:NO];
    });
}
