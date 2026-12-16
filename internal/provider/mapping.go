// Copyright (c) 2026 Develeap
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

// MapMonitorCommonFields maps common monitor fields from API response to Terraform types.
// This is shared between MonitorResource and MonitorsDataSource to avoid duplication.
func MapMonitorCommonFields(monitor *hyperping.Monitor, diags *diag.Diagnostics) MonitorCommonFields {
	result := MonitorCommonFields{
		ID:                 types.StringValue(monitor.UUID),
		Name:               types.StringValue(monitor.Name),
		URL:                types.StringValue(monitor.URL),
		Protocol:           types.StringValue(monitor.Protocol),
		HTTPMethod:         types.StringValue(monitor.HTTPMethod),
		CheckFrequency:     types.Int64Value(int64(monitor.CheckFrequency)),
		ExpectedStatusCode: types.StringValue(string(monitor.ExpectedStatusCode)),
		FollowRedirects:    types.BoolValue(monitor.FollowRedirects),
		Paused:             types.BoolValue(monitor.Paused),
	}

	// Handle regions
	result.Regions = mapStringSliceToList(monitor.Regions, diags)

	// Handle request headers (convert []RequestHeader to map)
	result.RequestHeaders = mapRequestHeadersToTFList(monitor.RequestHeaders, diags)

	// Handle request body
	if monitor.RequestBody != "" {
		result.RequestBody = types.StringValue(monitor.RequestBody)
	} else {
		result.RequestBody = types.StringNull()
	}

	// Handle port
	if monitor.Port != nil {
		result.Port = types.Int64Value(int64(*monitor.Port))
	} else {
		result.Port = types.Int64Null()
	}

	// Handle alerts_wait (0 means not set; -1 means disabled and must be preserved)
	if monitor.AlertsWait != 0 {
		result.AlertsWait = types.Int64Value(int64(monitor.AlertsWait))
	} else {
		result.AlertsWait = types.Int64Null()
	}

	// Handle escalation_policy UUID and name
	if monitor.EscalationPolicy != nil && monitor.EscalationPolicy.UUID != "" {
		result.EscalationPolicy = types.StringValue(monitor.EscalationPolicy.UUID)
		result.EscalationPolicyName = types.StringValue(monitor.EscalationPolicy.Name)
	} else {
		result.EscalationPolicy = types.StringNull()
		result.EscalationPolicyName = types.StringValue("")
	}

	// Handle is_down (derived from status field)
	result.IsDown = types.BoolValue(monitor.Status == "down")

	// Handle DNS-protocol fields
	if monitor.DNSRecordType != nil && *monitor.DNSRecordType != "" {
		result.DNSRecordType = types.StringValue(*monitor.DNSRecordType)
	} else {
		result.DNSRecordType = types.StringNull()
	}
	if monitor.DNSNameserver != nil && *monitor.DNSNameserver != "" {
		result.DNSNameserver = types.StringValue(*monitor.DNSNameserver)
	} else {
		result.DNSNameserver = types.StringNull()
	}
	if monitor.DNSExpectedAnswer != nil && *monitor.DNSExpectedAnswer != "" {
		result.DNSExpectedAnswer = types.StringValue(*monitor.DNSExpectedAnswer)
	} else {
		result.DNSExpectedAnswer = types.StringNull()
	}

	// Handle required_keyword
	if monitor.RequiredKeyword != nil && *monitor.RequiredKeyword != "" {
		result.RequiredKeyword = types.StringValue(*monitor.RequiredKeyword)
	} else {
		result.RequiredKeyword = types.StringNull()
	}

	// Handle status (read-only)
	result.Status = types.StringValue(monitor.Status)

	// Handle ssl_expiration (read-only, nullable)
	if monitor.SSLExpiration != nil {
		result.SSLExpiration = types.Int64Value(int64(*monitor.SSLExpiration))
	} else {
		result.SSLExpiration = types.Int64Null()
	}

	// Handle SSL/domain expiry alert settings and domain_expiration (read-only, nullable)
	result.SSLAlertDays = intPtrToTF(monitor.SSLAlertDays)
	result.IPVersion = intPtrToTF(monitor.IPVersion)
	result.ShowURL = boolPtrToTF(monitor.ShowURL)
	result.Timeout = intPtrToTF(monitor.Timeout)
	result.DoubleCheck = boolPtrToTF(monitor.DoubleCheck)
	result.RepeatEvery = intPtrToTF(monitor.RepeatEvery)
	result.DefaultSeverity = stringPtrToTF(monitor.DefaultSeverity)
	result.VerifySSL = boolPtrToTF(monitor.VerifySSL)
	result.ExternalID = stringPtrToTF(monitor.ExternalID)
	result.SortOrder = intPtrToTF(monitor.SortOrder)
	result.GroupID = intPtrToTF(monitor.GroupID)
	result.SSLReminders = boolPtrToTF(monitor.SSLReminders)
	result.SSLNotifyOnChange = boolPtrToTF(monitor.SSLNotifyOnChange)
	result.DomainAlertDays = intPtrToTF(monitor.DomainAlertDays)
	result.DomainExpiration = intPtrToTF(monitor.DomainExpiration)

	// Handle project_uuid
	if monitor.ProjectUUID != "" {
		result.ProjectUUID = types.StringValue(monitor.ProjectUUID)
	} else {
		result.ProjectUUID = types.StringNull()
	}

	return result
}

// MonitorCommonFields contains fields shared between resource and data source models.
type MonitorCommonFields struct {
	ID                   types.String
	Name                 types.String
	URL                  types.String
	Protocol             types.String
	HTTPMethod           types.String
	CheckFrequency       types.Int64
	Regions              types.List
	RequestHeaders       types.List // List of objects with name/value
	RequestBody          types.String
	ExpectedStatusCode   types.String
	FollowRedirects      types.Bool
	Paused               types.Bool
	Port                 types.Int64
	AlertsWait           types.Int64
	EscalationPolicy     types.String
	EscalationPolicyName types.String
	DNSRecordType        types.String
	DNSNameserver        types.String
	DNSExpectedAnswer    types.String
	RequiredKeyword      types.String
	Status               types.String
	IsDown               types.Bool
	SSLExpiration        types.Int64
	SSLAlertDays         types.Int64
	GroupID              types.Int64
	SortOrder            types.Int64
	ExternalID           types.String
	DoubleCheck          types.Bool
	RepeatEvery          types.Int64
	DefaultSeverity      types.String
	VerifySSL            types.Bool
	Timeout              types.Int64
	ShowURL              types.Bool
	IPVersion            types.Int64
	SSLReminders         types.Bool
	SSLNotifyOnChange    types.Bool
	DomainAlertDays      types.Int64
	DomainExpiration     types.Int64
	ProjectUUID          types.String
}

// mapStringSliceToList converts a Go string slice to a Terraform List.
func mapStringSliceToList(slice []string, diags *diag.Diagnostics) types.List {
	if len(slice) == 0 {
		return types.ListNull(types.StringType)
	}

	values := make([]attr.Value, len(slice))
	for i, v := range slice {
		values[i] = types.StringValue(v)
	}

	list, listDiags := types.ListValue(types.StringType, values)
	diags.Append(listDiags...)
	return list
}

// RequestHeaderAttrTypes returns the attribute types for request headers.
func RequestHeaderAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"name":   types.StringType,
		"value":  types.StringType,
		"secret": types.BoolType,
	}
}

// monitorReferenceAttrTypes returns the attribute types for the outage monitor nested object.
func monitorReferenceAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"uuid":     types.StringType,
		"name":     types.StringType,
		"url":      types.StringType,
		"protocol": types.StringType,
	}
}

// acknowledgedByAttrTypes returns the attribute types for the outage acknowledged_by nested object.
func acknowledgedByAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"uuid":  types.StringType,
		"email": types.StringType,
		"name":  types.StringType,
	}
}

// nullifyRequestHeaderValues returns a copy of a request_headers list with every
// nested `value` set to null while preserving the header names and secret
// flags. The `value` field is write-only (TF-09): it must never be persisted
// to state, but the names are kept so the configured header set is reflected
// in state and on import.
func nullifyRequestHeaderValues(list types.List, diags *diag.Diagnostics) types.List {
	if list.IsNull() || list.IsUnknown() {
		return list
	}

	elems := list.Elements()
	objType := types.ObjectType{AttrTypes: RequestHeaderAttrTypes()}
	newElems := make([]attr.Value, 0, len(elems))
	for _, e := range elems {
		obj, ok := e.(types.Object)
		if !ok {
			newElems = append(newElems, e)
			continue
		}
		secret := attrBool(obj.Attributes())
		obj, objDiags := types.ObjectValue(RequestHeaderAttrTypes(), map[string]attr.Value{
			"name":   obj.Attributes()["name"],
			"value":  types.StringNull(),
			"secret": secret,
		})
		diags.Append(objDiags...)
		newElems = append(newElems, obj)
	}

	newList, listDiags := types.ListValue(objType, newElems)
	diags.Append(listDiags...)
	return newList
}

// mapRequestHeadersToTFList converts []RequestHeader to a Terraform List of objects.
func mapRequestHeadersToTFList(headers []hyperping.RequestHeader, diags *diag.Diagnostics) types.List {
	if len(headers) == 0 {
		return types.ListNull(types.ObjectType{AttrTypes: RequestHeaderAttrTypes()})
	}

	values := make([]attr.Value, len(headers))
	for i, h := range headers {
		// The secret flag is not in the hyperping-go model: false here,
		// set from the raw response by applySecretHeaderFlags.
		obj, objDiags := types.ObjectValue(RequestHeaderAttrTypes(), map[string]attr.Value{
			"name":   types.StringValue(h.Name),
			"value":  types.StringValue(h.Value),
			"secret": types.BoolValue(false),
		})
		diags.Append(objDiags...)
		values[i] = obj
	}

	list, listDiags := types.ListValue(types.ObjectType{AttrTypes: RequestHeaderAttrTypes()}, values)
	diags.Append(listDiags...)
	return list
}

// HealthcheckCommonFields contains the shared healthcheck fields mapped from API responses.
// Used by resource, single data source, and list data source to avoid triple duplication.
type HealthcheckCommonFields struct {
	ID               types.String
	PublicID         types.String
	Name             types.String
	PingURL          types.String
	Cron             types.String
	Timezone         types.String
	PeriodValue      types.Int64
	PeriodType       types.String
	GracePeriodValue types.Int64
	GracePeriodType  types.String
	EscalationPolicy types.String
	IsPaused         types.Bool
	IsDown           types.Bool
	Period           types.Int64
	GracePeriod      types.Int64
	LastPing         types.String
	CreatedAt        types.String
}

// MapHealthcheckCommonFields maps a hyperping.Healthcheck to shared typed fields.
// Returns a struct with explicit Null values for all fields if hc is nil.
func MapHealthcheckCommonFields(hc *hyperping.Healthcheck) HealthcheckCommonFields {
	if hc == nil {
		return HealthcheckCommonFields{
			ID:               types.StringNull(),
			PublicID:         types.StringNull(),
			Name:             types.StringNull(),
			PingURL:          types.StringNull(),
			Cron:             types.StringNull(),
			Timezone:         types.StringNull(),
			PeriodValue:      types.Int64Null(),
			PeriodType:       types.StringNull(),
			GracePeriodValue: types.Int64Null(),
			GracePeriodType:  types.StringNull(),
			EscalationPolicy: types.StringNull(),
			IsPaused:         types.BoolNull(),
			IsDown:           types.BoolNull(),
			Period:           types.Int64Null(),
			GracePeriod:      types.Int64Null(),
			LastPing:         types.StringNull(),
			CreatedAt:        types.StringNull(),
		}
	}
	f := HealthcheckCommonFields{
		ID:               types.StringValue(hc.UUID),
		PublicID:         types.StringNull(),
		Name:             types.StringValue(hc.Name),
		PingURL:          types.StringValue(hc.PingURL),
		IsDown:           types.BoolValue(hc.IsDown),
		IsPaused:         types.BoolValue(hc.IsPaused),
		Period:           types.Int64Value(int64(hc.Period)),
		GracePeriod:      types.Int64Value(int64(hc.GracePeriod)),
		GracePeriodValue: types.Int64Value(int64(hc.GracePeriodValue)),
		GracePeriodType:  types.StringValue(hc.GracePeriodType),
	}

	// Legacy healthchecks may have no public id yet (NULL or empty).
	if hc.PublicUUID != nil {
		f.PublicID = stringOrNull(*hc.PublicUUID)
	}
	if hc.Cron != "" {
		f.Cron = types.StringValue(hc.Cron)
	} else {
		f.Cron = types.StringNull()
	}
	// GET and PUT return the timezone as "tz", POST as "timezone":
	// GetTimezone reads either (reading only Timezone lost the timezone of
	// cron healthchecks on refresh: "was Europe/Berlin, but now null").
	// The timezone only applies to a cron schedule: the API also stores one
	// (UTC by default) for period-based healthchecks, where it stays null.
	if hc.Cron != "" {
		f.Timezone = stringOrNull(hc.GetTimezone())
	} else {
		f.Timezone = types.StringNull()
	}
	if hc.PeriodValue != nil {
		f.PeriodValue = types.Int64Value(int64(*hc.PeriodValue))
	} else {
		f.PeriodValue = types.Int64Null()
	}
	if hc.PeriodType != "" {
		f.PeriodType = types.StringValue(hc.PeriodType)
	} else {
		f.PeriodType = types.StringNull()
	}
	if hc.EscalationPolicy != nil {
		f.EscalationPolicy = types.StringValue(hc.EscalationPolicy.UUID)
	} else {
		f.EscalationPolicy = types.StringNull()
	}
	if hc.LastPing != "" {
		f.LastPing = types.StringValue(hc.LastPing)
	} else {
		f.LastPing = types.StringNull()
	}
	if hc.CreatedAt != "" {
		f.CreatedAt = types.StringValue(hc.CreatedAt)
	} else {
		f.CreatedAt = types.StringNull()
	}

	return f
}

// MapOutageNestedObjects builds the monitor and acknowledged_by nested objects from an outage.
// Returns null objects if the outage or its monitor reference is missing/empty.
func MapOutageNestedObjects(outage *hyperping.Outage, diags *diag.Diagnostics) (types.Object, types.Object) {
	if outage == nil {
		return types.ObjectNull(monitorReferenceAttrTypes()), types.ObjectNull(acknowledgedByAttrTypes())
	}

	// Guard against zero-value MonitorReference (all empty strings from malformed API response)
	var monitorObj types.Object
	if outage.Monitor.UUID == "" && outage.Monitor.Name == "" && outage.Monitor.URL == "" {
		monitorObj = types.ObjectNull(monitorReferenceAttrTypes())
	} else {
		obj, objDiags := types.ObjectValue(monitorReferenceAttrTypes(), map[string]attr.Value{
			"uuid":     types.StringValue(outage.Monitor.UUID),
			"name":     types.StringValue(outage.Monitor.Name),
			"url":      types.StringValue(outage.Monitor.URL),
			"protocol": types.StringValue(outage.Monitor.Protocol),
		})
		diags.Append(objDiags...)
		monitorObj = obj
	}

	var ackObj types.Object
	if outage.AcknowledgedBy != nil {
		obj, ackDiags := types.ObjectValue(acknowledgedByAttrTypes(), map[string]attr.Value{
			"uuid":  types.StringValue(outage.AcknowledgedBy.UUID),
			"email": types.StringValue(outage.AcknowledgedBy.Email),
			"name":  types.StringValue(outage.AcknowledgedBy.Name),
		})
		diags.Append(ackDiags...)
		ackObj = obj
	} else {
		ackObj = types.ObjectNull(acknowledgedByAttrTypes())
	}

	return monitorObj, ackObj
}

// mapTFListToRequestHeaders converts a Terraform List to []RequestHeader.
func mapTFListToRequestHeaders(list types.List, diags *diag.Diagnostics) []hyperping.RequestHeader {
	if list.IsNull() || list.IsUnknown() {
		return nil
	}

	elements := list.Elements()
	headers := make([]hyperping.RequestHeader, 0, len(elements))

	for _, elem := range elements {
		obj, ok := elem.(types.Object)
		if !ok {
			diags.AddError("Invalid header element", "Expected object type for header element")
			continue
		}

		attrs := obj.Attributes()
		name, okName := attrs["name"].(types.String)
		if !okName {
			diags.AddError("Invalid header name", "Expected string type for header name field")
			continue
		}
		value, okValue := attrs["value"].(types.String)
		if !okValue {
			diags.AddError("Invalid header value", "Expected string type for header value field")
			continue
		}

		if !name.IsNull() && !value.IsNull() {
			headers = append(headers, hyperping.RequestHeader{
				Name:  name.ValueString(),
				Value: value.ValueString(),
			})
		}
	}

	return headers
}
