package application

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"strings"
	"unicode/utf8"

	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
)

var utf8BOM = []byte("\xef\xbb\xbf")

// inputLabels 是模板字段之外两列的表头。
var inputLabels = map[string]map[string]string{
	supplydomain.InputSupplyPrice:  {"zh-CN": "供货价", "zh-TW": "供貨價", "en-US": "Supply price"},
	supplydomain.InputPaymentProof: {"zh-CN": "付款凭证文件名", "zh-TW": "付款憑證檔名", "en-US": "Payment proof file name"},
}

// ImportBatch 解析 CSV 并按同一套规则提交，全部合格才写入。
func (s *Service) ImportBatch(input ImportInput) (*SubmitResult, error) {
	if len(input.Content) > supplydomain.MaxCSVBytes {
		return nil, supplycontract.ErrCSVTooLarge
	}
	content := bytes.TrimPrefix(input.Content, utf8BOM)
	if !utf8.Valid(content) {
		return nil, supplycontract.ErrCSVEncoding
	}
	_, accountType, err := s.openSpec(input.SpecID)
	if err != nil {
		return nil, err
	}
	rows, rowErrors, err := parseCSV(content, *accountType, input.Proofs)
	if err != nil {
		return nil, err
	}
	if len(rowErrors) > 0 {
		return &SubmitResult{Errors: rowErrors}, nil
	}
	return s.submit(submission{
		supplierID: input.SupplierID, adminID: input.AdminID, specID: input.SpecID,
		sourceDeclared: input.SourceDeclared, source: supplydomain.BatchSourceCSV,
	}, rows)
}

// ImportTemplate 生成只有表头的导入模板；带 BOM，表格软件才能正确识别中文。
func (s *Service) ImportTemplate(specID uint, locale string) ([]byte, error) {
	_, accountType, err := s.openSpec(specID)
	if err != nil {
		return nil, err
	}
	columns := importColumns(*accountType)
	header := make([]string, 0, len(columns))
	for _, column := range columns {
		label := column.labels[locale]
		if label == "" {
			label = column.key
		}
		header = append(header, label)
	}
	buffer := bytes.NewBuffer(append([]byte(nil), utf8BOM...))
	writer := csv.NewWriter(buffer)
	if err := writer.Write(header); err != nil {
		return nil, err
	}
	writer.Flush()
	return buffer.Bytes(), writer.Error()
}

type importColumn struct {
	key      string
	labels   map[string]string
	required bool
}

func importColumns(accountType supplydomain.AccountType) []importColumn {
	columns := make([]importColumn, 0, len(accountType.Fields)+2)
	for _, field := range accountType.Fields {
		columns = append(columns, importColumn{key: field.Key, labels: field.Labels, required: field.Required})
	}
	for _, key := range []string{supplydomain.InputSupplyPrice, supplydomain.InputPaymentProof} {
		columns = append(columns, importColumn{key: key, labels: inputLabels[key], required: true})
	}
	return columns
}

func parseCSV(content []byte, accountType supplydomain.AccountType, proofs map[string]uint) ([]draftRow, []RowError, error) {
	reader := csv.NewReader(bytes.NewReader(content))
	reader.FieldsPerRecord = -1
	header, err := reader.Read()
	if errors.Is(err, io.EOF) {
		return nil, nil, supplycontract.ErrBatchEmpty
	}
	if err != nil {
		return nil, []RowError{{Row: 1, Code: supplydomain.FieldErrMalformedRow}}, nil
	}
	keys, rowErrors := resolveHeader(header, importColumns(accountType))
	if len(rowErrors) > 0 {
		return nil, rowErrors, nil
	}

	var rows []draftRow
	for {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			line := 0
			var parseError *csv.ParseError
			if errors.As(err, &parseError) {
				line = parseError.Line
			}
			// 引号错位后后面的行都不可信，直接停在这里。
			return nil, append(rowErrors, RowError{Row: line, Code: supplydomain.FieldErrMalformedRow}), nil
		}
		if isBlank(record) {
			continue
		}
		line, _ := reader.FieldPos(0)
		if len(record) > len(keys) && !isBlank(record[len(keys):]) {
			rowErrors = append(rowErrors, RowError{Row: line, Code: supplydomain.FieldErrMalformedRow})
			continue
		}
		rows = append(rows, draftFromRecord(line, keys, record, proofs))
		if len(rows) > supplydomain.MaxBatchItems {
			return nil, nil, supplycontract.ErrBatchTooLarge
		}
	}
	return rows, rowErrors, nil
}

// resolveHeader 接受字段键或任一语言的列名。报错不回显表头内容：漏写表头时第一行可能就是凭据。
func resolveHeader(header []string, columns []importColumn) ([]string, []RowError) {
	keyByName := make(map[string]string, 4*len(columns))
	for _, column := range columns {
		keyByName[column.key] = column.key
		for _, label := range column.labels {
			keyByName[strings.ToLower(label)] = column.key
		}
	}
	var rowErrors []RowError
	keys := make([]string, 0, len(header))
	present := make(map[string]struct{}, len(header))
	for _, name := range header {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			keys = append(keys, "")
			continue
		}
		key, known := keyByName[strings.ToLower(trimmed)]
		if !known {
			rowErrors = append(rowErrors, RowError{Row: 1, Code: supplydomain.FieldErrUnknownField})
		}
		if _, repeated := present[key]; known && repeated {
			rowErrors = append(rowErrors, RowError{Row: 1, Field: key, Code: supplydomain.FieldErrRepeatedColumn})
		}
		present[key] = struct{}{}
		keys = append(keys, key)
	}
	for _, column := range columns {
		if _, ok := present[column.key]; column.required && !ok {
			rowErrors = append(rowErrors, RowError{Row: 1, Field: column.key, Code: supplydomain.FieldErrMissingColumn})
		}
	}
	return keys, rowErrors
}

func draftFromRecord(line int, keys, record []string, proofs map[string]uint) draftRow {
	row := draftRow{row: line, input: ItemInput{Values: make(map[string]string, len(keys))}}
	for i, value := range record {
		if i >= len(keys) {
			break
		}
		switch keys[i] {
		case "":
		case supplydomain.InputSupplyPrice:
			row.input.SupplyPrice = value
		case supplydomain.InputPaymentProof:
			name := strings.TrimSpace(value)
			row.input.PaymentProofID = proofs[name]
			if name != "" && row.input.PaymentProofID == 0 {
				row.proofError = supplydomain.FieldErrProofInvalid
			}
		default:
			row.input.Values[keys[i]] = value
		}
	}
	return row
}

func isBlank(record []string) bool {
	for _, value := range record {
		if strings.TrimSpace(value) != "" {
			return false
		}
	}
	return true
}
