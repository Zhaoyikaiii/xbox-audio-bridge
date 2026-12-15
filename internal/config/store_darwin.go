package config

/*
#cgo LDFLAGS: -framework CoreFoundation -framework Security
#include <Security/Security.h>

static CFMutableDictionaryRef tokenQuery(void) {
	CFMutableDictionaryRef query = CFDictionaryCreateMutable(
		NULL, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	CFDictionarySetValue(query, kSecClass, kSecClassGenericPassword);
	// Reuse the existing Keychain item after the command rename.
	CFDictionarySetValue(query, kSecAttrService, CFSTR("xbox-audio-bridge"));
	CFDictionarySetValue(query, kSecAttrAccount, CFSTR("tokens"));
	return query;
}

static OSStatus loadTokens(CFDataRef *data) {
	CFMutableDictionaryRef query = tokenQuery();
	CFDictionarySetValue(query, kSecReturnData, kCFBooleanTrue);
	CFTypeRef result = NULL;
	OSStatus status = SecItemCopyMatching(query, &result);
	CFRelease(query);
	*data = (CFDataRef)result;
	return status;
}

static OSStatus saveTokens(const UInt8 *bytes, CFIndex length) {
	CFMutableDictionaryRef query = tokenQuery();
	CFDataRef data = CFDataCreate(NULL, bytes, length);
	CFDictionarySetValue(query, kSecValueData, data);
	OSStatus status = SecItemAdd(query, NULL);
	if (status == errSecDuplicateItem) {
		CFDictionaryRemoveValue(query, kSecValueData);
		const void *key = kSecValueData;
		const void *value = data;
		CFDictionaryRef update = CFDictionaryCreate(
			NULL, &key, &value, 1, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
		status = SecItemUpdate(query, update);
		CFRelease(update);
	}
	CFRelease(data);
	CFRelease(query);
	return status;
}
*/
import "C"

import (
	"encoding/json"
	"fmt"
	"os"
	"unsafe"
)

type Store struct{}

func Default() (Store, error) { return Store{}, nil }

func (Store) Load() (Tokens, error) {
	var data C.CFDataRef
	switch status := C.loadTokens(&data); status {
	case C.errSecItemNotFound:
		return Tokens{}, os.ErrNotExist
	case C.errSecSuccess:
		defer C.CFRelease(C.CFTypeRef(data))
		raw := unsafe.Slice((*byte)(unsafe.Pointer(C.CFDataGetBytePtr(data))), int(C.CFDataGetLength(data)))
		var tokens Tokens
		err := json.Unmarshal(raw, &tokens)
		return tokens, err
	default:
		return Tokens{}, fmt.Errorf("read macOS Keychain item (OSStatus %d)", status)
	}
}

func (Store) Save(tokens Tokens) error {
	raw, err := json.Marshal(tokens)
	if err != nil {
		return err
	}
	defer clear(raw)
	if status := C.saveTokens((*C.UInt8)(unsafe.Pointer(&raw[0])), C.CFIndex(len(raw))); status != C.errSecSuccess {
		return fmt.Errorf("write macOS Keychain item (OSStatus %d)", status)
	}
	return nil
}
