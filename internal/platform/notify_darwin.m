#import <Foundation/Foundation.h>
#import <UserNotifications/UserNotifications.h>
#include "_cgo_export.h"

@interface LanNotes : NSObject <UNUserNotificationCenterDelegate>
@end

@implementation LanNotes
// 用户点了一条通知。从通知中心里清掉的不算
- (void)userNotificationCenter:(UNUserNotificationCenter *)center
	didReceiveNotificationResponse:(UNNotificationResponse *)r
			 withCompletionHandler:(void (^)(void))done {
	if ([r.actionIdentifier isEqualToString:UNNotificationDefaultActionIdentifier])
		noteClicked((char *)r.notification.request.identifier.UTF8String);
	done();
}
// 系统把程序当成正在前台时默认不弹。程序没有窗口，一律要弹
- (void)userNotificationCenter:(UNUserNotificationCenter *)center
	   willPresentNotification:(UNNotification *)n
		 withCompletionHandler:(void (^)(UNNotificationPresentationOptions))done {
	done(UNNotificationPresentationOptionBanner | UNNotificationPresentationOptionList | UNNotificationPresentationOptionSound);
}
@end

static LanNotes *notes; // 系统那边不替我们留着，要自己拿住

// 不是从 .app 里运行的没有标识，这时一碰 currentNotificationCenter 程序就会崩溃
int notesStart(void) {
	@autoreleasepool {
		if (!NSBundle.mainBundle.bundleIdentifier) return 0;
		notes = [LanNotes new];
		UNUserNotificationCenter.currentNotificationCenter.delegate = notes;
		return 1;
	}
}

static const int64_t waitLimit = 3 * NSEC_PER_SEC;

// 0 还没回答或者不知道，1 不让弹，2 可以
int notesState(void) {
	@autoreleasepool {
		if (!notes) return 0;
		__block int out = 0;
		dispatch_semaphore_t got = dispatch_semaphore_create(0);
		[UNUserNotificationCenter.currentNotificationCenter getNotificationSettingsWithCompletionHandler:^(UNNotificationSettings *s) {
			if (s.authorizationStatus == UNAuthorizationStatusDenied) out = 1;
			else if (s.authorizationStatus != UNAuthorizationStatusNotDetermined) out = 2;
			dispatch_semaphore_signal(got);
		}];
		return dispatch_semaphore_wait(got, dispatch_time(DISPATCH_TIME_NOW, waitLimit)) == 0 ? out : 0;
	}
}

void notesAsk(void) {
	@autoreleasepool {
		if (!notes) return;
		[UNUserNotificationCenter.currentNotificationCenter
			requestAuthorizationWithOptions:UNAuthorizationOptionAlert | UNAuthorizationOptionSound
						  completionHandler:^(BOOL ok, NSError *err) {}];
	}
}

// 成功返回 NULL，失败返回原因（用完要 free）
char *notesPost(const char *ident, const char *title, const char *sub, const char *body) {
	@autoreleasepool {
		if (!notes) return strdup("还没有接上系统通知");
		UNMutableNotificationContent *c = [UNMutableNotificationContent new];
		c.title = [NSString stringWithUTF8String:title] ?: @"";
		c.subtitle = [NSString stringWithUTF8String:sub] ?: @"";
		c.body = [NSString stringWithUTF8String:body] ?: @"";
		c.sound = UNNotificationSound.defaultSound;
		UNNotificationRequest *r = [UNNotificationRequest requestWithIdentifier:[NSString stringWithUTF8String:ident] content:c trigger:nil];
		__block NSString *why = nil;
		dispatch_semaphore_t got = dispatch_semaphore_create(0);
		[UNUserNotificationCenter.currentNotificationCenter addNotificationRequest:r withCompletionHandler:^(NSError *err) {
			if (err) why = err.localizedDescription ?: @"未知原因";
			dispatch_semaphore_signal(got);
		}];
		if (dispatch_semaphore_wait(got, dispatch_time(DISPATCH_TIME_NOW, waitLimit)) != 0) return strdup("系统没有回应");
		return why ? strdup(why.UTF8String) : NULL;
	}
}
