// Package testsql contains static SQL fixtures used only by integration tests.
package testsql

import _ "embed"

//go:embed sql/seed_v4.sql
var SeedV4 string

//go:embed sql/seed_v6.sql
var SeedV6 string

//go:embed sql/has_to_qualifier.sql
var HasToQualifier string

//go:embed sql/has_cocos.sql
var HasCocos string

//go:embed sql/project_root.sql
var ProjectRoot string

//go:embed sql/count_edges.sql
var CountEdges string

//go:embed sql/count_files.sql
var CountFiles string

//go:embed sql/count_symbols.sql
var CountSymbols string

//go:embed sql/count_fts.sql
var CountFTS string

//go:embed sql/count_projects.sql
var CountProjects string

//go:embed sql/count_cocos.sql
var CountCocos string

//go:embed sql/set_schema_version.sql
var SetSchemaVersion string

//go:embed sql/project_revision.sql
var ProjectRevision string

//go:embed sql/enroll_project.sql
var EnrollProject string

//go:embed sql/project_ids.sql
var ProjectIDs string

//go:embed sql/foreign_keys.sql
var ForeignKeys string

//go:embed sql/database_list.sql
var DatabaseList string

//go:embed sql/edge_target.sql
var EdgeTarget string

//go:embed sql/edge_target_and_name.sql
var EdgeTargetAndName string

//go:embed sql/reject_delete.sql
var RejectDelete string

//go:embed sql/drop_reject_delete.sql
var DropRejectDelete string

//go:embed sql/reject_symbol_update.sql
var RejectSymbolUpdate string

//go:embed sql/reject_resolution_update.sql
var RejectResolutionUpdate string

//go:embed sql/drop_reject_update.sql
var DropRejectUpdate string
