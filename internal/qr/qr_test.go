package qr

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestBuildParseVectors(t *testing.T) {
	vectors := []struct {
		name string
		data Data
		code string
	}{
		{
			name: "merchant with amount and reference",
			data: Data{Type: Merchant, RecipientID: "DEMO-M265-001", AmountTambala: 12345, Name: "Mwayi Market", City: "Blantyre", Reference: "INV-42"},
			code: "00020101021126420009pay265.mw0108merchant0213DEMO-M265-0015204000053034545406123.455802MW5912Mwayi Market6008Blantyre62100506INV-4263045E92",
		},
		{
			name: "merchant without amount",
			data: Data{Type: Merchant, RecipientID: "DEMO-M265-001", Name: "Mwayi Market", City: "Blantyre"},
		},
		{
			name: "personal without amount",
			data: Data{Type: Personal, RecipientID: "fake-personal-002", Name: "Fictional User", City: "Lilongwe"},
			code: "00020101021126460009pay265.mw0108personal0217fake-personal-0025204000053034545802MW5914Fictional User6008Lilongwe6304A056",
		},
		{
			name: "personal with amount",
			data: Data{Type: Personal, RecipientID: "fake-personal-002", AmountTambala: 4500, Name: "Fictional User", City: "Lilongwe"},
		},
	}

	for _, vector := range vectors {
		t.Run(vector.name, func(t *testing.T) {
			code, err := Build(vector.data)
			if err != nil {
				t.Fatalf("Build returned error: %v", err)
			}
			if vector.code != "" && code != vector.code {
				t.Fatalf("Build returned\n%s\nwant\n%s", code, vector.code)
			}
			parsed, err := Parse(code)
			if err != nil {
				t.Fatalf("Parse returned error: %v", err)
			}
			if parsed != vector.data {
				t.Fatalf("Parse returned %+v, want %+v", parsed, vector.data)
			}
		})
	}
}

func TestCRC16CheckVector(t *testing.T) {
	if got := CRC16([]byte("123456789")); got != 0x29B1 {
		t.Fatalf("CRC16 vector got %04X, want 29B1", got)
	}
}

func TestParseRejectsInvalidVectors(t *testing.T) {
	validCode, err := Build(Data{Type: Merchant, RecipientID: "DEMO-M265-001", Name: "Mwayi Market", City: "Blantyre"})
	if err != nil {
		t.Fatal(err)
	}
	payload := validCode[:len(validCode)-8]
	missingCountryPayload := strings.Replace(payload, "5802MW", "", 1)
	missingCountryCRCInput := missingCountryPayload + "6304"
	missingCountryCode := missingCountryCRCInput + fmt.Sprintf("%04X", CRC16([]byte(missingCountryCRCInput)))
	wrongCRC := validCode[:len(validCode)-1] + "0"
	if validCode[len(validCode)-1] == '0' {
		wrongCRC = validCode[:len(validCode)-1] + "1"
	}
	oneCharacterTamper := strings.Replace(validCode, "DEMO-M265-001", "DEMO-M265-002", 1)

	tests := []struct {
		name    string
		code    string
		wantErr error
	}{
		{name: "malformed input", code: "00020101", wantErr: ErrInvalidCode},
		{name: "wrong CRC", code: wrongCRC, wantErr: ErrCRC},
		{name: "missing required country field", code: missingCountryCode, wantErr: ErrInvalidCode},
		{name: "one-character tamper", code: oneCharacterTamper, wantErr: ErrCRC},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Parse(test.code)
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("Parse returned %v, want %v", err, test.wantErr)
			}
		})
	}
}

func TestBuildRejectsInvalidData(t *testing.T) {
	base := Data{Type: Merchant, RecipientID: "DEMO-M265-001", Name: "Mwayi Market", City: "Blantyre"}
	tests := []struct {
		name string
		edit func(*Data)
	}{
		{name: "unsupported type", edit: func(data *Data) { data.Type = "unknown" }},
		{name: "negative amount", edit: func(data *Data) { data.AmountTambala = -1 }},
		{name: "no recipient", edit: func(data *Data) { data.RecipientID = "" }},
		{name: "too long recipient", edit: func(data *Data) { data.RecipientID = strings.Repeat("A", 71) }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			data := base
			test.edit(&data)
			if _, err := Build(data); !errors.Is(err, ErrInvalidData) {
				t.Fatalf("Build returned %v, want ErrInvalidData", err)
			}
		})
	}
}
