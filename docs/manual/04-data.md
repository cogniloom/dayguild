# Data exchange

## Rehearse a task import

**Test case** · Use the packaged `examples/jira.csv` file in an empty test project. The two rows have identical titles and due dates but different descriptions and states.

1. Choose **Import** and select **Jira**. Open the example. Confirm the destination project and the Summary, Description, Status and Due date mappings.
2. Map Doing to an active status and Done to a completed status. Leave duplicate skipping enabled.

![Jira import preview with one ready task and one duplicate](figures/figure-import.png)

*Figure 13. Expected preview before writing any records. One task is ready and the second is skipped.*

3. Select **Import 1 task** once. Verify **Launch pilot** in All work, with description `Demo, one` and due date `2027-01-03`. A second preview should skip both rows. Cancel the second import.

## Import contract and recovery

Dayguild parses files and pasted rows in the browser. Confirming sends mapped task data to the selected project. Import creates new, unassigned tasks. Review project rules before the first batch.

| Input | Constraint or default |
| --- | --- |
| Encoding and size | UTF-8, up to 5 MiB. Extract archives first. |
| Table | Up to 2,000 rows and 150 columns. Use one header row or enable No header row. |
| Delimited text | Comma, semicolon or tab. Paste tab-separated spreadsheet rows with their header. |
| Dates | Prefer ISO `YYYY-MM-DD`. Select day-first or month-first for other supported formats. Time of day is discarded. |
| Mapping | Title is required. Review both status mappings and defaults for unsupported item types and priorities. |
| Duplicate detection | Matching title and due date within this import and among visible active records. Case differences in the title do not distinguish tasks. |
| Writes | Transactional batches of at most 50 tasks. A completed batch remains saved after a later failure. |

### Resume after an interrupted import

1. Stop submitting. Record the last confirmed batch count. Check **Operation history** and the unfiltered **All work** view in the target project.
2. Compare the source with saved records by title and due date. Decide if any same-title rows actually represent separate tasks.
3. Preview again with duplicate skipping enabled. Inspect skipped and invalid rows. Correct mappings before submitting only the verified remainder.
4. Verify the total and sample records. Assign members or agents explicitly after the import.

A duplicate skip is not an update. Hidden records may escape the preview. Keep the original file until reconciliation. Flat transfers omit assignments, attachments, comments, hierarchy, custom fields, history, links and permissions.

## Export and verify a filtered view

Open a project. Apply the filters and verify the resulting count before choosing **Export**. All matching records are included across pages. A concurrent change can stop the export to avoid mixing revisions.

![Export dialog with GitHub Projects selected as the TSV destination](figures/figure-export.png)

*Figure 14. Export for another product creates a local file. No destination account is contacted.*

| Option | Contents |
| --- | --- |
| CSV spreadsheet | Visible columns. Spreadsheet formula prefixes are neutralized. |
| JSON records | Record data including calculated values and versions. |
| Product preset | Supported task fields with destination names and format, subject to field permissions. May include fields hidden in the view. |

For the rehearsal, select **GitHub Projects · TSV → Download file**. Open the TSV locally. Check for Title and Body headers and the value `Demo, one` in one field. Import into the destination using its own process. Some products require an intermediate spreadsheet or an API client.

**Scope** · A task export is unsuitable for disaster recovery. Preserve database volumes and keys for a full local restore. Keep exported files in protected storage.
