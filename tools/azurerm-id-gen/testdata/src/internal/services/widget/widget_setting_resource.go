package widget

import (
	"fmt"
	"strings"

	"github.com/hashicorp/go-azure-sdk/resource-manager/widget/2024-01-01/settings"
	"github.com/hashicorp/terraform-provider-azurerm/internal/tf/pluginsdk"
)

// A setting whose id is its target's id and its name joined by "|": the
// parser splits it and hands the parts to the ARM id type, whose own
// segments describe an id the provider never imports.
func resourceWidgetSetting() *pluginsdk.Resource {
	return &pluginsdk.Resource{
		Create: resourceWidgetSettingCreate,
		Importer: pluginsdk.ImporterValidatingResourceId(func(id string) error {
			_, err := ParseWidgetSettingID(id)
			return err
		}),
	}
}

func resourceWidgetSettingCreate(d *pluginsdk.ResourceData, meta interface{}) error {
	id := settings.NewScopedSettingID(d.Get("target_resource_id").(string), d.Get("name").(string))
	d.SetId(fmt.Sprintf("%s|%s", id.Scope, id.SettingName))
	return nil
}

func ParseWidgetSettingID(id string) (*settings.ScopedSettingId, error) {
	v := strings.Split(id, "|")
	if len(v) != 2 {
		return nil, fmt.Errorf("expected the id to be two parts joined by |")
	}
	identifier := settings.NewScopedSettingID(v[0], v[1])
	return &identifier, nil
}

// The same split with no count of parts checked: refused.
func resourceWidgetSettingLoose() *pluginsdk.Resource {
	return &pluginsdk.Resource{
		Importer: pluginsdk.ImporterValidatingResourceId(func(id string) error {
			_, err := parseLooseSettingID(id)
			return err
		}),
	}
}

func parseLooseSettingID(id string) (*settings.ScopedSettingId, error) {
	v := strings.Split(id, "|")
	identifier := settings.NewScopedSettingID(v[0], v[1])
	return &identifier, nil
}
