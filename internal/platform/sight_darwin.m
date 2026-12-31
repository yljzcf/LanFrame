#import <Foundation/Foundation.h>
#import <ImageIO/ImageIO.h>
#import <Vision/Vision.h>
#include <string.h>

// 系统的坐标从左下角算起，换成从左上角算
static NSArray *boxes(NSArray *found) {
	NSMutableArray *out = [NSMutableArray array];
	for (VNDetectedObjectObservation *o in found) {
		if (o.confidence < 0.5) continue;
		CGRect r = o.boundingBox;
		[out addObject:@[ @(r.origin.x), @(1 - r.origin.y - r.size.height), @(r.size.width), @(r.size.height) ]];
	}
	return out;
}

char *sightLook(const void *data, int size) {
	@autoreleasepool {
		NSData *d = [NSData dataWithBytesNoCopy:(void *)data length:size freeWhenDone:NO];
		CGImageSourceRef src = CGImageSourceCreateWithData((__bridge CFDataRef)d, NULL);
		if (!src) return NULL;
		// 缩小再认，又快又省内存；按拍摄方向转正
		CGImageRef img = CGImageSourceCreateThumbnailAtIndex(src, 0, (__bridge CFDictionaryRef)@{
			(id)kCGImageSourceCreateThumbnailFromImageAlways : @YES,
			(id)kCGImageSourceCreateThumbnailWithTransform : @YES,
			(id)kCGImageSourceThumbnailMaxPixelSize : @1280,
		});
		CFRelease(src);
		if (!img) return NULL;
		VNDetectFaceRectanglesRequest *faces = [VNDetectFaceRectanglesRequest new];
		VNDetectHumanRectanglesRequest *upper = [VNDetectHumanRectanglesRequest new], *full = [VNDetectHumanRectanglesRequest new];
		upper.upperBodyOnly = YES;
		full.upperBodyOnly = NO;
		BOOL ok = [[[VNImageRequestHandler alloc] initWithCGImage:img options:@{}] performRequests:@[ faces, upper, full ] error:nil];
		CGImageRelease(img);
		if (!ok) return NULL;
		NSData *json = [NSJSONSerialization dataWithJSONObject:@{@"faces" : boxes(faces.results), @"upper" : boxes(upper.results), @"full" : boxes(full.results)} options:0 error:nil];
		if (!json) return NULL;
		return strndup(json.bytes, json.length);
	}
}
