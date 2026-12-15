#import <AVFoundation/AVFoundation.h>
#include <stdatomic.h>

// -2 = no request, -1 = waiting for the system's permission prompt.
static atomic_int permission = -2;

int microphoneAuthorization(void) {
    @autoreleasepool {
        AVAuthorizationStatus status = [AVCaptureDevice authorizationStatusForMediaType:AVMediaTypeAudio];
        if (status != AVAuthorizationStatusNotDetermined) {
            return status == AVAuthorizationStatusAuthorized;
        }
        int unrequested = -2;
        if (atomic_compare_exchange_strong(&permission, &unrequested, -1)) {
            [AVCaptureDevice requestAccessForMediaType:AVMediaTypeAudio completionHandler:^(BOOL granted) {
                atomic_store(&permission, granted ? 1 : 0);
            }];
        }
        return atomic_load(&permission);
    }
}
