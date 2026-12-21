package binnenkern

import (
	"fmt"
	"math"
	"slices"
)

// Custom functions receive declared scalar values only. Their return values
// are proposals validated by the same engine as a native action.
type Operation func(record, input Row) (Row, error)
type Extension struct {
	Handler       string
	Reads, Writes []string
}

func (a *Engine) operation(d Action) Operation {
	name := d.Extension.Handler
	if name == "percentage" && d.Percent != nil {
		return func(row, input Row) (Row, error) {
			if len(row) != 1 {
				return nil, forbidden
			}
			for k, v := range row {
				n, ok := v.(float64)
				if !ok || n < 0 {
					return nil, forbidden
				}
				return Row{k: math.Round(n*float64(*d.Percent)) / 100}, nil
			}
			return nil, forbidden
		}
	}
	return a.opt.Operations[name]
}
func (a *Engine) checkExtension(d Action, r *Resource) error {
	ext := d.Extension
	if ext == nil {
		return nil
	}
	if a.operation(d) == nil || d.Event != "" || d.After != "" || len(ext.Writes) == 0 || len(d.Set) > 0 {
		return fmt.Errorf("invalid extension binding")
	}
	for _, key := range append(slices.Clone(ext.Reads), ext.Writes...) {
		f := r.field(key)
		if f == nil || f.historyExcluded() || f.Managed || f.Ref != "" || f.Key == "version" || f.Key == "id" {
			return fmt.Errorf("unsupported extension field %s", key)
		}
	}
	if ext.Handler == "percentage" && (d.Percent == nil || *d.Percent < 0 || *d.Percent > 100 || len(ext.Reads) != 1 || !slices.Equal(ext.Reads, ext.Writes) || r.field(ext.Reads[0]).Type != "number") {
		return fmt.Errorf("percentage requires one amount and a rate from 0 to 100")
	}
	return nil
}
func (a *Engine) compute(d Action, r *Resource, x, values Row) (err error) {
	ext := d.Extension
	if ext == nil {
		return nil
	}
	defer func() {
		if recover() != nil {
			err = fmt.Errorf("operation failed")
		}
	}()
	row, input := Row{}, Row{}
	for _, k := range ext.Reads {
		row[k] = x[r.field(k).Key]
	}
	for _, k := range d.Inputs {
		input[k] = values[k]
		delete(values, k)
	}
	output, e := a.operation(d)(row, input)
	if e != nil {
		return fmt.Errorf("operation rejected inputs")
	}
	if len(output) == 0 {
		return fmt.Errorf("empty operation result")
	}
	for k, v := range output {
		if !slices.Contains(ext.Writes, k) || !r.field(k).check(v) {
			return fmt.Errorf("undeclared or invalid operation effect")
		}
		values[k] = v
	}
	return nil
}
