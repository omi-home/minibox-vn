// Khi chép mẫu: đổi đường dẫn hợp đồng ở dòng go:generate thành contracts/openapi/<svc>.yaml.

// Package gen chứa code HTTP sinh từ openapi.yaml của service mẫu.
package gen

//go:generate go tool oapi-codegen -config oapi-codegen.yaml -o api.gen.go ../../../openapi.yaml
