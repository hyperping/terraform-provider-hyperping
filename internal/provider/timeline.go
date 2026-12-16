// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

func sameInstant(a, b string) bool {
	x, err := time.Parse(time.RFC3339Nano, a)
	if err != nil {
		return false
	}
	y, err := time.Parse(time.RFC3339Nano, b)
	return err == nil && x.Equal(y)
}

// readInstant retains the user's spelling when the API adds milliseconds or converts to UTC.
func readInstant(prior types.String, value string) types.String {
	if sameInstant(prior.ValueString(), value) {
		return prior
	}
	return types.StringValue(value)
}

func translationAttribute(field string, maxLength int) schema.MapAttribute {
	return schema.MapAttribute{
		Description: "Translations of " + field + " by two-letter language code. Keep English in " + field + ". Omit to preserve existing translations, or set {} to remove them.",
		Optional:    true, Computed: true, ElementType: types.StringType,
		PlanModifiers: []planmodifier.Map{mapplanmodifier.UseStateForUnknown()},
		Validators: []validator.Map{
			mapvalidator.AlsoRequires(path.MatchRoot(field)),
			mapvalidator.KeysAre(stringvalidator.OneOf("fr", "de", "ru", "nl", "es", "it", "pt", "ja", "zh", "pl", "sv")),
			mapvalidator.ValueStringsAre(StringLength(1, maxLength)),
		},
	}
}

func localized(english types.String, translations types.Map) hyperping.LocalizedText {
	text := hyperping.LocalizedText{En: english.ValueString()}
	if english.IsNull() || english.IsUnknown() {
		return text
	}
	for code, raw := range translations.Elements() {
		value, ok := raw.(types.String)
		if !ok {
			continue
		}
		switch code {
		case "fr":
			text.Fr = value.ValueString()
		case "de":
			text.De = value.ValueString()
		case "ru":
			text.Ru = value.ValueString()
		case "nl":
			text.Nl = value.ValueString()
		case "es":
			text.Es = value.ValueString()
		case "it":
			text.It = value.ValueString()
		case "pt":
			text.Pt = value.ValueString()
		case "ja":
			text.Ja = value.ValueString()
		case "zh":
			text.Zh = value.ValueString()
		case "pl":
			text.Pl = value.ValueString()
		case "sv":
			text.Sv = value.ValueString()
		}
	}
	return text
}

func translationsOf(text hyperping.LocalizedText, prior types.Map) types.Map {
	values := map[string]attr.Value{}
	for code, value := range map[string]string{
		"fr": text.Fr,
		"de": text.De,
		"ru": text.Ru,
		"nl": text.Nl,
		"es": text.Es,
		"it": text.It,
		"pt": text.Pt,
		"ja": text.Ja,
		"zh": text.Zh,
		"pl": text.Pl,
		"sv": text.Sv,
	} {
		if value != "" {
			values[code] = types.StringValue(value)
		}
	}
	if len(values) == 0 && (prior.IsNull() || prior.IsUnknown()) {
		return types.MapNull(types.StringType)
	}
	return types.MapValueMust(types.StringType, values)
}
