package github

const (
	queryProject = `query($owner: String!, $number: Int!) {
					repositoryOwner(login: $owner) {
						... on ProjectV2Owner {
							projectV2(number: $number) {
								id
								fields(first: 100) {
									nodes {
										... on ProjectV2FieldCommon { id name }
										... on ProjectV2SingleSelectField { options { id name } }
									}
								}
							}
						}
					}
				}`
	queryProjectItems = `query($contentId: ID!) {
					node(id: $contentId) { ... on Issue { projectItems(first: 50) { nodes { id project { id } } } } }
				}`
	mutationAddProjectItem = `mutation($projectId: ID!, $contentId: ID!) {
						addProjectV2ItemById(input: { projectId: $projectId, contentId: $contentId }) { item { id } }
					}`
	mutationSetOption = `mutation($projectId: ID!, $itemId: ID!, $fieldId: ID!, $optionId: String!) {
					updateProjectV2ItemFieldValue(input: {
						projectId: $projectId, itemId: $itemId, fieldId: $fieldId, value: { singleSelectOptionId: $optionId }
					}) { projectV2Item { id } }
				}`
	queryParents = `query($owner: String!, $name: String!, $old: Int!, $new: Int!) {
					repository(owner: $owner, name: $name) {
						oldIssue: issue(number: $old) { id parent { id url } }
						newIssue: issue(number: $new) { id parent { id } }
					}
				}`
	mutationAddSubIssue = `mutation($issueId: ID!, $subIssueId: ID!) {
							addSubIssue(input: { issueId: $issueId, subIssueId: $subIssueId }) { issue { id } }
						}`
)
