package main

import (
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

type junitTestSuites struct {
	XMLName xml.Name         `xml:"testsuites"`
	Suites  []junitTestSuite `xml:"testsuite"`
}

type junitTestSuite struct {
	Name     string `xml:"name,attr"`
	Tests    int    `xml:"tests,attr"`
	Failures int    `xml:"failures,attr"`
	// Required by the JUnit schema; core has no error outcome, so it is always 0.
	Errors    int             `xml:"errors,attr"`
	Skipped   int             `xml:"skipped,attr"`
	TestCases []junitTestCase `xml:"testcase"`
}

type junitTestCase struct {
	ClassName string        `xml:"classname,attr"`
	Name      string        `xml:"name,attr"`
	Failure   *junitFailure `xml:"failure,omitempty"`
	Skipped   *junitSkipped `xml:"skipped,omitempty"`
	SystemOut string        `xml:"system-out,omitempty"`
}

type junitFailure struct {
	Message string `xml:"message,attr"`
	Type    string `xml:"type,attr,omitempty"`
	Text    string `xml:",chardata"`
}

type junitSkipped struct {
	Message string `xml:"message,attr,omitempty"`
}

// formatReportJUnit builds a JUnit XML document with one testsuite for the run and one testcase
// per DiffResult.
func formatReportJUnit(results []DiffResult) ([]byte, error) {
	suite := junitTestSuite{
		Name: "soroban-budget-core",
	}
	for _, res := range results {
		name := res.Metric
		if name == "" {
			name = "function"
		}
		tc := junitTestCase{
			ClassName: res.FunctionName,
			Name:      name,
		}
		switch {
		case res.Regression:
			suite.Failures++
			reasons := regressionReasons(res)
			msg := strings.Join(reasons, "; ")
			if msg == "" {
				msg = "budget regression"
			}
			tc.Failure = &junitFailure{
				Message: msg,
				Type:    "regression",
				Text:    fmt.Sprintf("function=%s metric=%s baseline=%d new=%d %s", res.FunctionName, res.Metric, res.BaselineValue, res.NewValue, msg),
			}
		case res.Unavailable:
			suite.Skipped++
			tc.Skipped = &junitSkipped{Message: "not reported"}
		case res.Failed:
			suite.Skipped++
			tc.Skipped = &junitSkipped{Message: "not measured"}
		case res.Added:
			tc.SystemOut = fmt.Sprintf("new function: %s=%d", res.Metric, res.NewValue)
		case res.Removed:
			tc.SystemOut = "removed function"
		}
		suite.TestCases = append(suite.TestCases, tc)
		suite.Tests++
	}

	doc := junitTestSuites{Suites: []junitTestSuite{suite}}
	out, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), append(out, '\n')...), nil
}

func writeReportJUnit(path string, results []DiffResult) error {
	data, err := formatReportJUnit(results)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}
