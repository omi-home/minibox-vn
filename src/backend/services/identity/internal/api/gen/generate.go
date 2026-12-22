// Package gen chứa code HTTP sinh từ contracts/openapi/identity.yaml.
package gen

//go:generate go tool oapi-codegen -config oapi-codegen.yaml -o identity.gen.go ../../../../../../../contracts/openapi/identity.yaml
