package qr

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	CurrencyCode = "454" // MWK, ISO 4217 numeric code.
	CountryCode  = "MW"
	SchemeID     = "pay265.mw"
)

type Type string

const (
	Merchant Type = "merchant"
	Personal Type = "personal"
)

type Data struct {
	Type          Type
	RecipientID   string
	AmountTambala int64 // Zero means that the payer enters an amount.
	Name          string
	City          string
	Reference     string
}

var (
	ErrInvalidData = errors.New("invalid EMV QR data")
	ErrInvalidCode = errors.New("invalid EMV QR code")
	ErrCRC         = errors.New("EMV QR CRC mismatch")
)

// Build serializes a Pay265 EMV merchant-presented payload and its CRC.
func Build(data Data) (string, error) {
	if err := validateData(data); err != nil {
		return "", err
	}

	accountInfo := tlv("00", SchemeID) + tlv("01", string(data.Type)) + tlv("02", data.RecipientID)
	var payload strings.Builder
	for _, field := range []struct{ tag, value string }{
		{"00", "01"},
		{"01", "11"},
		{"26", accountInfo},
		{"52", "0000"},
		{"53", CurrencyCode},
	} {
		payload.WriteString(tlv(field.tag, field.value))
	}
	if data.AmountTambala > 0 {
		payload.WriteString(tlv("54", formatAmount(data.AmountTambala)))
	}
	payload.WriteString(tlv("58", CountryCode))
	payload.WriteString(tlv("59", data.Name))
	payload.WriteString(tlv("60", data.City))
	if data.Reference != "" {
		payload.WriteString(tlv("62", tlv("05", data.Reference)))
	}
	crcInput := payload.String() + "6304"
	return crcInput + fmt.Sprintf("%04X", CRC16([]byte(crcInput))), nil
}

// Parse validates the final CRC and decodes the Pay265 account template.
func Parse(code string) (Data, error) {
	if len(code) < 8 || !utf8.ValidString(code) {
		return Data{}, ErrInvalidCode
	}
	fields, err := parseTLV(code)
	if err != nil {
		return Data{}, fmt.Errorf("%w: %v", ErrInvalidCode, err)
	}
	if len(fields) == 0 || fields[len(fields)-1].tag != "63" || len(fields[len(fields)-1].value) != 4 {
		return Data{}, fmt.Errorf("%w: CRC must be the final four-character field", ErrInvalidCode)
	}
	crcField := fields[len(fields)-1]
	crcStart := len(code) - 8
	if strings.ToUpper(crcField.value) != fmt.Sprintf("%04X", CRC16([]byte(code[:crcStart+4]))) {
		return Data{}, ErrCRC
	}
	root := make(map[string]string, len(fields))
	for _, field := range fields[:len(fields)-1] {
		root[field.tag] = field.value
	}
	if root["00"] != "01" || root["01"] != "11" || len(root["52"]) != 4 || !digits(root["52"]) || root["53"] != CurrencyCode || root["58"] != CountryCode {
		return Data{}, fmt.Errorf("%w: unsupported EMV payload, currency, or country", ErrInvalidCode)
	}

	accountFields, ok := root["26"]
	if !ok {
		return Data{}, fmt.Errorf("%w: Pay265 merchant account template is missing", ErrInvalidCode)
	}
	accountParts, err := parseTLV(accountFields)
	if err != nil {
		return Data{}, fmt.Errorf("%w: malformed Pay265 account template: %v", ErrInvalidCode, err)
	}
	account := make(map[string]string, len(accountParts))
	for _, field := range accountParts {
		account[field.tag] = field.value
	}
	if account["00"] != SchemeID || account["02"] == "" {
		return Data{}, fmt.Errorf("%w: unsupported Pay265 account template", ErrInvalidCode)
	}

	data := Data{Type: Type(account["01"]), RecipientID: account["02"], Name: root["59"], City: root["60"]}
	if data.Type != Merchant && data.Type != Personal {
		return Data{}, fmt.Errorf("%w: unsupported recipient type", ErrInvalidCode)
	}
	if amount, found := root["54"]; found {
		data.AmountTambala, err = parseAmount(amount)
		if err != nil {
			return Data{}, fmt.Errorf("%w: invalid transaction amount", ErrInvalidCode)
		}
	}
	if additional, found := root["62"]; found {
		parts, err := parseTLV(additional)
		if err != nil {
			return Data{}, fmt.Errorf("%w: malformed additional data", ErrInvalidCode)
		}
		for _, field := range parts {
			if field.tag == "05" {
				data.Reference = field.value
			}
		}
	}
	if err := validateData(data); err != nil {
		return Data{}, fmt.Errorf("%w: %v", ErrInvalidCode, err)
	}
	return data, nil
}

// CRC16 implements CRC-16/CCITT-FALSE, as used by the EMV MPM CRC field.
func CRC16(data []byte) uint16 {
	crc := uint16(0xFFFF)
	for _, b := range data {
		crc ^= uint16(b) << 8
		for bit := 0; bit < 8; bit++ {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

type field struct {
	tag, value string
}

func tlv(tag, value string) string {
	return tag + fmt.Sprintf("%02d", len([]byte(value))) + value
}

func parseTLV(input string) ([]field, error) {
	fields := make([]field, 0)
	seen := make(map[string]bool)
	previousTag := ""
	for offset := 0; offset < len(input); {
		if len(input)-offset < 4 {
			return nil, errors.New("truncated tag or length")
		}
		tag, lengthText := input[offset:offset+2], input[offset+2:offset+4]
		if !digits(tag) || !digits(lengthText) {
			return nil, errors.New("tag and length must be two decimal digits")
		}
		if seen[tag] {
			return nil, fmt.Errorf("duplicate tag %s", tag)
		}
		if previousTag != "" && tag < previousTag {
			return nil, errors.New("TLV fields are out of order")
		}
		seen[tag] = true
		previousTag = tag
		length, _ := strconv.Atoi(lengthText)
		offset += 4
		if length > len(input)-offset {
			return nil, fmt.Errorf("tag %s length exceeds remaining payload", tag)
		}
		value := input[offset : offset+length]
		if !utf8.ValidString(value) {
			return nil, fmt.Errorf("tag %s is not valid UTF-8", tag)
		}
		fields = append(fields, field{tag: tag, value: value})
		offset += length
	}
	return fields, nil
}

func validateData(data Data) error {
	if data.Type != Merchant && data.Type != Personal {
		return fmt.Errorf("%w: type must be merchant or personal", ErrInvalidData)
	}
	if data.RecipientID == "" || len([]byte(data.RecipientID)) > 70 {
		return fmt.Errorf("%w: recipient ID length must be 1 to 70 bytes", ErrInvalidData)
	}
	if data.AmountTambala < 0 {
		return fmt.Errorf("%w: amount cannot be negative", ErrInvalidData)
	}
	if len(data.Name) == 0 || len([]byte(data.Name)) > 25 || len([]byte(data.City)) == 0 || len([]byte(data.City)) > 15 {
		return fmt.Errorf("%w: name must be 1 to 25 bytes and city 1 to 15 bytes", ErrInvalidData)
	}
	if !emvCharacters(data.RecipientID) || !emvCharacters(data.Name) || !emvCharacters(data.City) || !emvCharacters(data.Reference) {
		return fmt.Errorf("%w: Pay265 QR text fields must use EMV alphanumeric special characters", ErrInvalidData)
	}
	if len(data.Reference) > 25 {
		return fmt.Errorf("%w: reference exceeds 25 bytes", ErrInvalidData)
	}
	if data.AmountTambala > 0 && len(formatAmount(data.AmountTambala)) > 13 {
		return fmt.Errorf("%w: amount is too large", ErrInvalidData)
	}
	return nil
}

func emvCharacters(value string) bool {
	for _, r := range value {
		if r > 127 || !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune(" !\"#$%&'()*+,-./:;<=>?@[]^_`{|}~", r)) {
			return false
		}
	}
	return true
}

func formatAmount(amountTambala int64) string {
	return fmt.Sprintf("%d.%02d", amountTambala/100, amountTambala%100)
}

func parseAmount(amount string) (int64, error) {
	parts := strings.Split(amount, ".")
	if len(parts) != 2 || parts[0] == "" || len(parts[1]) != 2 || !digits(parts[0]) || !digits(parts[1]) {
		return 0, errors.New("amount must have exactly two decimal places")
	}
	whole, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || whole > (int64(^uint64(0)>>1)-99)/100 {
		return 0, errors.New("amount out of range")
	}
	fraction, _ := strconv.ParseInt(parts[1], 10, 64)
	amountTambala := whole*100 + fraction
	if amountTambala <= 0 {
		return 0, errors.New("amount must be positive")
	}
	return amountTambala, nil
}

func digits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
