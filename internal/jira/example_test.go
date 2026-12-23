package jira_test

import (
	"fmt"

	"github.com/drakonico/drakspire-api/internal/jira"
)

func ExampleExtractOrderBy() {
	jql := `project = ENG AND summary ~ "order by date" ORDER BY priority DESC, created ASC`
	fmt.Println(jira.ExtractOrderBy(jql))
	// Output:
	// priority DESC, created ASC
}
