// Package gen chứa code HTTP sinh từ contracts/openapi/bff-admin.yaml.
package gen

//go:generate go tool oapi-codegen -config oapi-codegen.yaml -o bff_admin.gen.go ../../../../../../../contracts/openapi/bff-admin.yaml
