package settings

import "github.com/hashicorp/go-azure-helpers/resourcemanager/resourceids"

// ScopedSettingId is a setting on any resource: a scope, then the
// setting's own name.
type ScopedSettingId struct {
	Scope       string
	SettingName string
}

func NewScopedSettingID(scope string, settingName string) ScopedSettingId {
	return ScopedSettingId{
		Scope:       scope,
		SettingName: settingName,
	}
}

func (id ScopedSettingId) Segments() []resourceids.Segment {
	return []resourceids.Segment{
		resourceids.ScopeSegment("scope", "/subscriptions/12345678-1234-9876-4563-123456789012/resourceGroups/some-resource-group"),
		resourceids.StaticSegment("staticProviders", "providers", "providers"),
		resourceids.ResourceProviderSegment("staticMicrosoftWidget", "Microsoft.Widget", "Microsoft.Widget"),
		resourceids.StaticSegment("staticSettings", "settings", "settings"),
		resourceids.UserSpecifiedSegment("settingName", "name"),
	}
}
