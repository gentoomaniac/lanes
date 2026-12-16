package api

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestNotificationReasonsMatchTheirEnumTagAndConstants(t *testing.T) {
	t.Parallel()
	field, ok := reflect.TypeOf(notification{}).FieldByName("Reason")
	if !ok {
		t.Fatal("notification has no Reason")
	}
	var fromTag []notificationReason
	for _, reason := range strings.Split(field.Tag.Get("enum"), ",") {
		fromTag = append(fromTag, notificationReason(reason))
	}
	if !slices.Equal(fromTag, notificationReasons) {
		t.Errorf("enum tag of Reason is %v, notificationReasons is %v", fromTag, notificationReasons)
	}

	declared := constValues(t, "notifications.go", "notificationReason")
	if len(declared) != len(notificationReasons) {
		t.Errorf("notifications.go declares %d reasons, notificationReasons has %d", len(declared), len(notificationReasons))
	}
	for _, reason := range notificationReasons {
		if !declared[string(reason)] {
			t.Errorf("notificationReasons has %q, which is not declared", reason)
		}
	}
}
