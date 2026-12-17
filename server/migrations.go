// Copyright (C) 2019-2024 Chrystian Huot <chrystian@huot.qc.ca>
// Modified by Thinline Dynamic Solutions
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.
//
// You should have received a copy of the GNU General Public License
// along with this program.  If not, see <http://www.gnu.org/licenses/>

package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/lib/pq"
)

// migrateAccesses - REMOVED: Access codes functionality has been removed
func migrateAccesses(db *Database) error {
	// Access codes are no longer supported - this migration does nothing
	return nil
}

func migrateApikeys(db *Database) error {
	var (
		err   error
		query string
		rows  *sql.Rows
		tx    *sql.Tx

		apikeyId sql.NullInt64
		disabled sql.NullBool
		ident    sql.NullString
		key      sql.NullString
		order    sql.NullInt32
		systems  sql.NullString
	)

	formatError := errorFormatter("migration", "migrateApikeys")

	if _, err = db.Exec(`SELECT COUNT(*) FROM "rdioScannerApiKeys"`); err != nil {
		return nil
	}

	log.Println("migrating apikeys...")

	if tx, err = db.Sql.Begin(); err != nil {
		return formatError(err, "")
	}

	query = `SELECT "_id", "disabled", "ident", "key", "order", "systems" FROM "rdioScannerApiKeys"`
	if rows, err = tx.Query(query); err != nil {
		tx.Rollback()
		return formatError(err, query)
	}

	for rows.Next() {
		apikey := NewApikey()

		if err = rows.Scan(&apikeyId, &disabled, &ident, &key, &order, &systems); err != nil {
			continue
		}

		if apikeyId.Valid {
			apikey.Id = uint64(apikeyId.Int64)
		} else {
			continue
		}

		if disabled.Valid {
			apikey.Disabled = disabled.Bool
		}

		if ident.Valid {
			apikey.Ident = escapeQuotes(ident.String)
		}

		if key.Valid {
			apikey.Key = escapeQuotes(key.String)
		}

		if order.Valid {
			apikey.Order = uint(order.Int32)
		}

		if systems.Valid {
			apikey.Systems = systems.String
		}

		query = fmt.Sprintf(`INSERT INTO "apikeys" ("apikeyId", "disabled", "ident", "key", "order", "systems") VALUES (%d, %t, '%s', '%s', %d, '%s')`, apikey.Id, apikey.Disabled, apikey.Ident, apikey.Key, apikey.Order, apikey.Systems)
		if _, err = tx.Exec(query); err != nil {
			log.Println(formatError(err, query))
		}
	}

	rows.Close()

	query = `DROP TABLE "rdioScannerApiKeys"`
	if _, err = tx.Exec(query); err != nil {
		log.Println(formatError(err, query))
	}

	if err = tx.Commit(); err != nil {
		tx.Rollback()
		return formatError(err, "")
	}

	return nil
}

func migrateCalls(db *Database) error {
	var (
		err   error
		query string
		rows  *sql.Rows
		tx    *sql.Tx

		systems    = map[int32]int32{}
		talkgroups = map[int32]map[int32]int32{}

		timestamp int64

		callId        sql.NullInt32
		audio         sql.NullString
		audioFilename sql.NullString
		audioMime     sql.NullString
		dateTime      sql.NullTime
		frequencies   sql.NullString
		frequency     sql.NullInt32
		patches       sql.NullString
		source        sql.NullInt32
		sources       sql.NullString
		systemId      sql.NullInt32
		systemRef     sql.NullInt32
		talkgroupId   sql.NullInt32
		talkgroupRef  sql.NullInt32
	)

	formatError := errorFormatter("migration", "migrateCalls")

	if _, err = db.Exec(`SELECT COUNT(*) FROM "rdioScannerCalls"`); err != nil {
		return nil
	}

	log.Println("migrating calls...")

	query = `SELECT s."systemId", s."systemRef", t."talkgroupId", t."talkgroupRef" FROM "systems" AS s LEFT JOIN "talkgroups" AS t`
	if rows, err = db.Sql.Query(query); err != nil {
		return formatError(err, query)
	}

	for rows.Next() {
		if err = rows.Scan(&systemId, &systemRef, &talkgroupId, &talkgroupRef); err != nil {
			continue
		}

		if systemId.Valid && systemRef.Valid && talkgroupId.Valid && talkgroupRef.Valid {
			if systems[systemRef.Int32] == 0 {
				systems[systemRef.Int32] = systemId.Int32
				talkgroups[systemRef.Int32] = map[int32]int32{}
			}

			talkgroups[systemRef.Int32][talkgroupRef.Int32] = talkgroupId.Int32
		}
	}

	rows.Close()

	if tx, err = db.Sql.Begin(); err != nil {
		return formatError(err, "")
	}

	query = `SELECT "id", "audio", "audioName", "audioType", "dateTime", "frequencies", "frequency", "patches", "source", "sources", "system", "talkgroup" FROM "rdioScannerCalls"`
	if rows, err = tx.Query(query); err != nil {
		tx.Rollback()
		return formatError(err, query)
	}

	for rows.Next() {
		call := NewCall()

		if err = rows.Scan(&callId, &audio, &audioFilename, &audioMime, &dateTime, &frequencies, &frequency, &patches, &source, &sources, &systemRef, &talkgroupRef); err != nil {
			continue
		}

		if callId.Valid {
			call.Id = uint64(callId.Int32)
		} else {
			continue
		}

		if audio.Valid && len(audio.String) > 0 {
			call.Audio = []byte(audio.String)
		} else {
			continue
		}

		if audioFilename.Valid {
			call.AudioFilename = escapeQuotes(audioFilename.String)
		}

		if audioMime.Valid {
			call.AudioMime = audioMime.String
		}

		if dateTime.Valid {
			timestamp = dateTime.Time.UnixMilli()
		} else {
			continue
		}

		if !systemRef.Valid || systems[systemRef.Int32] == 0 {
			continue
		}

		if !talkgroupRef.Valid || talkgroups[systemRef.Int32][talkgroupRef.Int32] == 0 {
			continue
		}

		var frequencyValue int64 = 0

		if frequencies.Valid && len(frequencies.String) > 0 {
			var f any
			if err = json.Unmarshal([]byte(frequencies.String), &f); err == nil {
				switch v := f.(type) {
				case []any:
					for _, v := range v {
						switch m := v.(type) {
						case map[string]any:
							switch val := m["freq"].(type) {
							case float64:
								if val > 0 {
									frequencyValue = int64(val)
								}
							}
						}
						if frequencyValue > 0 {
							break
						}
					}
				}
			}
		} else if frequency.Valid && frequency.Int32 > 0 {
			frequencyValue = int64(frequency.Int32)
		}

		query = fmt.Sprintf(`INSERT INTO "calls" ("callId", "audio", "audioFilename", "audioMime", "siteRef", "systemId", "talkgroupId", "timestamp", "frequency") VALUES (%d, $1, '%s', '%s', 0, %d, %d, %d, %d)`, call.Id, call.AudioFilename, call.AudioMime, systems[systemRef.Int32], talkgroups[systemRef.Int32][talkgroupRef.Int32], timestamp, frequencyValue)

		if _, err = tx.Exec(query, call.Audio); err == nil {
			if patches.Valid && len(patches.String) > 0 {
				var f any
				if err = json.Unmarshal([]byte(patches.String), &f); err == nil {
					switch v := f.(type) {
					case []any:
						for _, v := range v {
							switch i := v.(type) {
							case float64:
								if i := talkgroups[systemRef.Int32][int32(i)]; i > 0 {
									query = fmt.Sprintf(`INSERT INTO "callPatches" ("callId", "talkgroupId") VALUES (%d, %d)`, call.Id, i)
									if _, err = tx.Exec(query); err != nil {
										log.Println(formatError(err, query))
									}
								}
							}
						}
					}
				}
			}

			if sources.Valid && len(sources.String) > 0 && sources.String != "[]" {
				var f any
				if err = json.Unmarshal([]byte(sources.String), &f); err == nil {
					switch v := f.(type) {
					case []any:
						for _, v := range v {
							switch m := v.(type) {
							case map[string]any:
								switch src := (m["src"]).(type) {
								case float64:
									if src > 0 {
										query = fmt.Sprintf(`INSERT INTO "callUnits" ("callId", "offset", "unitRef") VALUES (%d, %f, %f)`, call.Id, m["pos"], src)
										if _, err = tx.Exec(query); err != nil {
											log.Println(formatError(err, query))
										}
									}
								}
							}
						}
					}
				}

			} else if source.Valid && source.Int32 > 0 {
				var c int
				query = fmt.Sprintf(`SELECT COUNT(*) FROM "units" WHERE "systemId" = %d AND "unitRef" = %d`, systems[systemRef.Int32], source.Int32)
				if err = tx.QueryRow(query).Scan(&c); err == nil && c == 0 {
					query = fmt.Sprintf(`INSERT INTO "units" ("label", "systemId", "unitRef") VALUES(%d, %d, %d)`, source.Int32, systems[systemRef.Int32], source.Int32)
					if _, err = tx.Exec(query); err != nil {
						log.Println(formatError(err, query))
					} else {
						query = fmt.Sprintf(`INSERT INTO "callUnits" ("callId", "offset", "unitRef") VALUES (%d, %d, %d)`, call.Id, 0, source.Int32)
						if _, err = tx.Exec(query); err != nil {
							log.Println(formatError(err, query))
						}
					}

				} else if err != nil {
					log.Println(formatError(err, query))
				}
			}

		} else {
			log.Println(formatError(err, query))
		}
	}

	rows.Close()

	query = `DROP TABLE "rdioScannerCalls"`
	if _, err = tx.Exec(query); err != nil {
		log.Println(formatError(err, query))
	}

	if err = tx.Commit(); err != nil {
		tx.Rollback()
		return formatError(err, "")
	}

	return nil
}

func migrateCallsRefs(db *Database) error {
	var (
		err   error
		query string
		tx    *sql.Tx
		count int
		done  bool
	)

	formatError := errorFormatter("migration", "migrateCallsRefs")

	// Runs on every startup: stop at the first migrated call instead of
	// counting the whole table, which takes about a minute on big servers.
	query = `SELECT EXISTS (SELECT 1 FROM "calls" WHERE "systemRef" > 0 AND "talkgroupRef" > 0)`
	if err = db.Sql.QueryRow(query).Scan(&done); err == nil && done {
		// Already migrated
		return nil
	}

	log.Println("migrating calls refs (backfilling systemRef and talkgroupRef)...")

	if tx, err = db.Sql.Begin(); err != nil {
		return formatError(err, "")
	}

	// Update all calls with their systemRef and talkgroupRef
	query = `UPDATE "calls" AS c SET "systemRef" = s."systemRef", "talkgroupRef" = t."talkgroupRef" FROM "systems" AS s, "talkgroups" AS t WHERE c."systemId" = s."systemId" AND c."talkgroupId" = t."talkgroupId" AND (c."systemRef" = 0 OR c."talkgroupRef" = 0)`

	if _, err = tx.Exec(query); err != nil {
		tx.Rollback()
		return formatError(err, query)
	}

	// Verify migration by checking a few rows
	query = `SELECT COUNT(*) FROM "calls" WHERE "systemRef" = 0 OR "talkgroupRef" = 0`
	if err = tx.QueryRow(query).Scan(&count); err == nil && count > 0 {
		log.Printf("WARNING: %d calls still have missing refs after migration", count)
	}

	if err = tx.Commit(); err != nil {
		tx.Rollback()
		return formatError(err, "")
	}

	log.Println("calls refs migration completed")
	return nil
}

func migrateDirwatches(db *Database) error {
	var (
		err   error
		query string
		rows  *sql.Rows
		tx    *sql.Tx

		systems    = map[int32]int32{}
		talkgroups = map[int32]map[int32]int32{}

		refSystem    any
		refTalkgroup any

		delay        sql.NullInt32
		deleteAfter  sql.NullBool
		directory    sql.NullString
		dirwatchId   sql.NullInt64
		disabled     sql.NullBool
		extension    sql.NullString
		frequency    sql.NullInt32
		kind         sql.NullString
		mask         sql.NullString
		order        sql.NullInt32
		systemId     sql.NullInt32
		systemRef    sql.NullInt32
		talkgroupId  sql.NullInt32
		talkgroupRef sql.NullInt32
	)

	formatError := errorFormatter("migration", "migrateDirwatches")

	if _, err = db.Exec(`SELECT COUNT(*) FROM "rdioScannerDirwatches"`); err != nil {
		return nil
	}

	log.Println("migrating dirwatches...")

	query = `SELECT s."systemId", s."systemRef", t."talkgroupId", t."talkgroupRef" FROM "systems" AS s LEFT JOIN "talkgroups" AS t`
	if rows, err = db.Sql.Query(query); err != nil {
		return formatError(err, query)
	}

	for rows.Next() {
		if err = rows.Scan(&systemId, &systemRef, &talkgroupId, &talkgroupRef); err != nil {
			continue
		}

		if systemId.Valid && systemRef.Valid && talkgroupId.Valid && talkgroupRef.Valid {
			if systems[systemRef.Int32] == 0 {
				systems[systemRef.Int32] = systemId.Int32
				talkgroups[systemRef.Int32] = map[int32]int32{}
			}

			talkgroups[systemRef.Int32][talkgroupRef.Int32] = talkgroupId.Int32
		}
	}

	rows.Close()

	if tx, err = db.Sql.Begin(); err != nil {
		return formatError(err, "")
	}

	query = `SELECT "_id", "delay", "deleteAfter", "directory", "disabled", "extension", "frequency", "mask", "order", "systemId", "talkgroupId", "type" FROM "rdioScannerDirwatches"`
	if rows, err = tx.Query(query); err != nil {
		tx.Rollback()
		return formatError(err, query)
	}

	for rows.Next() {
		dirwatch := NewDirwatch()

		if err = rows.Scan(&dirwatchId, &delay, &deleteAfter, &directory, &disabled, &extension, &frequency, &mask, &order, &systemRef, &talkgroupRef, &kind); err != nil {
			continue
		}

		if dirwatchId.Valid {
			dirwatch.Id = uint64(dirwatchId.Int64)
		} else {
			continue
		}

		if delay.Valid {
			dirwatch.Delay = uint(delay.Int32)
		}

		if deleteAfter.Valid {
			dirwatch.DeleteAfter = deleteAfter.Bool
		}

		if directory.Valid && len(directory.String) > 0 {
			dirwatch.Directory = escapeQuotes(directory.String)
		} else {
			continue
		}

		if disabled.Valid {
			dirwatch.Disabled = disabled.Bool
		}

		if extension.Valid {
			dirwatch.Extension = escapeQuotes(extension.String)
		}

		if frequency.Valid {
			dirwatch.Frequency = uint(frequency.Int32)
		}

		if mask.Valid && len(mask.String) > 0 {
			dirwatch.Mask = escapeQuotes(mask.String)
		}

		if kind.Valid && len(kind.String) > 0 {
			dirwatch.Kind = kind.String
		}

		if order.Valid {
			dirwatch.Order = uint(order.Int32)
		}

		if systemRef.Valid && systems[systemRef.Int32] > 0 {
			refSystem = systems[systemRef.Int32]
		} else {
			refSystem = nil
		}

		if talkgroupId.Valid {
			refTalkgroup = talkgroups[systemRef.Int32][talkgroupRef.Int32]
		} else {
			refTalkgroup = nil
		}

		query = fmt.Sprintf(`INSERT INTO "dirwatches" ("dirwatchId", "delay", "deleteAfter", "directory", "disabled", "extension", "frequency", "mask", "order", "systemId", "talkgroupId", "type") VALUES (%d, %d, %t, '%s', %t, '%s', %d, '%s', %d, %d, %d, '%s')`, dirwatch.Id, dirwatch.Delay, dirwatch.DeleteAfter, dirwatch.Directory, dirwatch.Disabled, dirwatch.Extension, dirwatch.Frequency, dirwatch.Mask, dirwatch.Order, refSystem, refTalkgroup, dirwatch.Kind)
		if _, err = tx.Exec(query); err != nil {
			log.Println(formatError(err, query))
		}
	}

	rows.Close()

	query = `DROP TABLE "RdioScannerDirWatches"`
	if _, err = tx.Exec(`DROP TABLE "RdioScannerDirWatches"`); err != nil {
		log.Println(formatError(err, query))
	}

	if err = tx.Commit(); err != nil {
		tx.Rollback()
		return formatError(err, "")
	}

	return nil
}

func migrateDownstreams(db *Database) error {
	var (
		err   error
		query string
		rows  *sql.Rows
		tx    *sql.Tx

		apikey       sql.NullString
		disabled     sql.NullBool
		downstreamId sql.NullInt64
		order        sql.NullInt32
		systems      sql.NullString
		url          sql.NullString
	)

	formatError := errorFormatter("migration", "migrateDownstreams")

	if _, err = db.Exec(`SELECT COUNT(*) FROM "rdioScannerDownstreams"`); err != nil {
		return nil
	}

	log.Println("migrating downstreams...")

	if tx, err = db.Sql.Begin(); err != nil {
		return formatError(err, "")
	}

	query = `SELECT "_id", "apiKey", "disabled", "order", "systems", "url" FROM "rdioScannerDownstreams"`
	if rows, err = tx.Query(query); err != nil {
		tx.Rollback()
		return formatError(err, query)
	}

	for rows.Next() {
		downstream := NewDownstream(nil)

		if err = rows.Scan(&downstreamId, &apikey, &disabled, &order, &systems, &url); err != nil {
			continue
		}

		if downstreamId.Valid {
			downstream.Id = uint64(downstreamId.Int64)
		} else {
			continue
		}

		if apikey.Valid && len(apikey.String) > 0 {
			downstream.Apikey = escapeQuotes(apikey.String)
		} else {
			continue
		}

		if disabled.Valid {
			downstream.Disabled = disabled.Bool
		}

		if order.Valid {
			downstream.Order = uint(order.Int32)
		}

		if systems.Valid && len(systems.String) > 0 {
			downstream.Systems = systems.String
		} else {
			continue
		}

		if url.Valid && len(url.String) > 0 {
			downstream.Url = escapeQuotes(url.String)
		} else {
			continue
		}

		query = fmt.Sprintf(`INSERT INTO "downstreams" ("downstreamId", "apikey", "disabled", "order", "systems", "url") VALUES (%d, '%s', %t, %d, '%s', '%s')`, downstream.Id, downstream.Apikey, downstream.Disabled, downstream.Order, downstream.Systems, downstream.Url)
		if _, err = tx.Exec(query); err != nil {
			log.Println(formatError(err, query))
		}
	}

	rows.Close()

	query = `DROP TABLE "rdioScannerDownstreams"`
	if _, err = tx.Exec(query); err != nil {
		log.Println(formatError(err, query))
	}

	if err = tx.Commit(); err != nil {
		tx.Rollback()
		return formatError(err, "")
	}

	return nil
}

func migrateGroups(db *Database) error {
	var (
		err   error
		query string
		rows  *sql.Rows
		tx    *sql.Tx

		groups  = []*Group{}
		groupId sql.NullInt32
		label   sql.NullString
	)

	formatError := errorFormatter("migration", "migrateGroups")

	if _, err = db.Exec(`SELECT COUNT(*) FROM "rdioScannerGroups"`); err != nil {
		return nil
	}

	log.Println("migrating groups...")

	if tx, err = db.Sql.Begin(); err != nil {
		return formatError(err, "")
	}

	query = `SELECT "_id", "label" FROM "rdioScannerGroups"`
	if rows, err = tx.Query(query); err != nil {
		tx.Rollback()
		return formatError(err, query)
	}

	for rows.Next() {
		group := NewGroup()

		if err = rows.Scan(&groupId, &label); err != nil {
			continue
		}

		if groupId.Valid {
			group.Id = uint64(groupId.Int32)
		} else {
			continue
		}

		if label.Valid {
			group.Label = escapeQuotes(label.String)
		}

		groups = append(groups, group)
	}

	rows.Close()

	sort.Slice(groups, func(i int, j int) bool {
		return groups[i].Label < groups[j].Label
	})

	for i, group := range groups {
		group.Order = uint(i + 1)

		query = fmt.Sprintf(`INSERT INTO "groups" ("groupId", "label", "order") VALUES (%d, '%s', %d)`, group.Id, group.Label, group.Order)
		if _, err = tx.Exec(query); err != nil {
			log.Println(formatError(err, query))
		}
	}

	query = `DROP TABLE "rdioScannerGroups"`
	if _, err = tx.Exec(query); err != nil {
		log.Println(formatError(err, query))
	}

	if err = tx.Commit(); err != nil {
		tx.Rollback()
		return formatError(err, "")
	}

	return nil
}

func migrateLogs(db *Database) error {
	var (
		err   error
		query string
		rows  *sql.Rows
		tx    *sql.Tx

		timestamp int64

		dateTime sql.NullTime
		level    sql.NullString
		logId    sql.NullInt32
		message  sql.NullString
	)

	formatError := errorFormatter("migration", "migrateLogs")

	if _, err = db.Exec(`SELECT COUNT(*) FROM "rdioScannerLogs"`); err != nil {
		return nil
	}

	log.Println("migrating logs...")

	if tx, err = db.Sql.Begin(); err != nil {
		return formatError(err, "")
	}

	query = `SELECT "_id", "dateTime", "level", "message" FROM "rdioScannerLogs"`
	if rows, err = tx.Query(query); err != nil {
		tx.Rollback()
		return formatError(err, query)
	}

	for rows.Next() {
		l := NewLog()

		if err = rows.Scan(&logId, &dateTime, &level, &message); err != nil {
			continue
		}

		if logId.Valid {
			l.Id = uint(logId.Int32)
		} else {
			continue
		}

		if dateTime.Valid {
			timestamp = dateTime.Time.UnixMilli()
		} else {
			continue
		}

		if level.Valid && len(level.String) > 0 {
			l.Level = level.String
		} else {
			continue
		}

		if message.Valid && len(message.String) > 0 {
			l.Message = escapeQuotes(message.String)
		} else {
			continue
		}

		category := CategorizeLogMessage(message.String)
		query = `INSERT INTO "logs" ("logId", "level", "category", "message", "timestamp") VALUES ($1, $2, $3, $4, $5)`
		if _, err = tx.Exec(query, l.Id, l.Level, category, l.Message, timestamp); err != nil {
			log.Println(formatError(err, query))
		}
	}

	rows.Close()

	query = `DROP TABLE "rdioScannerLogs"`
	if _, err = tx.Exec(query); err != nil {
		log.Println(formatError(err, query))
	}

	if err = tx.Commit(); err != nil {
		tx.Rollback()
		return formatError(err, "")
	}

	return nil
}

func migrateMeta(db *Database) error {
	// Prepare migration table (v6 style) - don't drop it, we need it for tracking migrations
	_, err := prepareMigration(db)
	return err
}

// prepareMigration prepares the rdioScannerMeta table for tracking migrations (v6 style)
func prepareMigration(db *Database) (bool, error) {
	var (
		err     error
		verbose bool = true
		query   string
	)

	query = `SELECT COUNT(*) FROM "rdioScannerMeta"`

	if _, err = db.Exec(query); err != nil {
		// Table doesn't exist, check for SequelizeMeta (legacy)
		query = `SELECT COUNT(*) FROM "SequelizeMeta"`
		if _, err = db.Exec(query); err == nil {
			log.Println("Preparing for database migration")
			query = `ALTER TABLE "SequelizeMeta" RENAME TO "rdioScannerMeta"`
			_, err = db.Exec(query)
		} else {
			verbose = false
			// Create the table
			query = `CREATE TABLE IF NOT EXISTS "rdioScannerMeta" ("name" text NOT NULL UNIQUE PRIMARY KEY)`
			_, err = db.Exec(query)
		}
	}

	return verbose, err
}

// migrateWithSchema runs a migration with schema changes, tracking it in rdioScannerMeta (v6 style)
func (db *Database) migrateWithSchema(name string, schemas []string, verbose bool) error {
	var (
		count int = 0
		err   error
		query string
		tx    *sql.Tx
	)

	formatError := func(err error, query string) error {
		return fmt.Errorf("%s while doing %s", err.Error(), query)
	}

	query = fmt.Sprintf(`SELECT COUNT(*) FROM "rdioScannerMeta" WHERE "name" = '%s'`, escapeQuotes(name))

	if err = db.Sql.QueryRow(query).Scan(&count); err != nil {
		return formatError(err, query)
	}

	if count == 0 {
		if verbose {
			log.Printf("running database migration %s", name)
		}

		if tx, err = db.Sql.Begin(); err == nil {
			for _, query = range schemas {
				skip, skipErr := db.schemaChangeAlreadyApplied(query)
				if skipErr != nil {
					tx.Rollback()
					return formatError(skipErr, query)
				}
				if skip {
					continue
				}
				if _, err = tx.Exec(query); err != nil {
					tx.Rollback()
					return formatError(err, query)
				}
			}

			query = fmt.Sprintf(`INSERT INTO "rdioScannerMeta" ("name") VALUES ('%s')`, escapeQuotes(name))

			if _, err = tx.Exec(query); err != nil {
				tx.Rollback()
				return formatError(err, query)
			}

			if err = tx.Commit(); err != nil {
				tx.Rollback()
				return err
			}
		}
	}

	return nil
}

func migrateOptions(db *Database) error {
	var (
		err   error
		query string
		rows  *sql.Rows
		tx    *sql.Tx

		key   sql.NullString
		value sql.NullString
	)

	formatError := errorFormatter("migration", "migrateOptions")

	if _, err = db.Exec(`SELECT COUNT(*) FROM "rdioScannerConfigs"`); err != nil {
		return nil
	}

	log.Println("migrating options...")

	if tx, err = db.Sql.Begin(); err != nil {
		return formatError(err, "")
	}

	query = `SELECT "key", "val" FROM "rdioScannerConfigs"`
	if rows, err = tx.Query(query); err != nil {
		tx.Rollback()
		return formatError(err, query)
	}

	for rows.Next() {
		if err = rows.Scan(&key, &value); err != nil {
			continue
		}

		if !key.Valid || !value.Valid {
			continue
		}

		if key.String == "options" {
			var m map[string]any

			if err = json.Unmarshal([]byte(value.String), &m); err == nil {
				switch v := m["audioConversion"].(type) {
				case bool:
					if b, err := json.Marshal(v); err == nil {
						query = fmt.Sprintf(`INSERT INTO "options" ("key", "value") VALUES ('%s', '%s')`, "audioConversion", string(b))
						if _, err = tx.Exec(query); err != nil {
							log.Println(formatError(err, query))
						}
					}
				}
				switch v := m["autoPopulate"].(type) {
				case bool:
					if b, err := json.Marshal(v); err == nil {
						query = fmt.Sprintf(`INSERT INTO "options" ("key", "value") VALUES ('%s', '%s')`, "autoPopulate", string(b))
						if _, err = tx.Exec(query); err != nil {
							log.Println(formatError(err, query))
						}
					}
				}
				switch v := m["branding"].(type) {
				case string:
					if b, err := json.Marshal(v); err == nil {
						query = fmt.Sprintf(`INSERT INTO "options" ("key", "value") VALUES ('%s', '%s')`, "branding", escapeQuotes(string(b)))
						if _, err = tx.Exec(query); err != nil {
							log.Println(formatError(err, query))
						}
					}
				}
				switch v := m["dimmerDelay"].(type) {
				case float64:
					if b, err := json.Marshal(v); err == nil {
						query = fmt.Sprintf(`INSERT INTO "options" ("key", "value") VALUES ('%s', '%s')`, "dimmerDelay", string(b))
						if _, err = tx.Exec(query); err != nil {
							log.Println(formatError(err, query))
						}
					}
				}
				switch v := m["disableDuplicateDetection"].(type) {
				case bool:
					if b, err := json.Marshal(v); err == nil {
						query = fmt.Sprintf(`INSERT INTO "options" ("key", "value") VALUES ('%s', '%s')`, "disableDuplicateDetection", string(b))
						if _, err = tx.Exec(query); err != nil {
							log.Println(formatError(err, query))
						}
					}
				}
				switch v := m["duplicateDetectionTimeFrame"].(type) {
				case float64:
					if b, err := json.Marshal(v); err == nil {
						query = fmt.Sprintf(`INSERT INTO "options" ("key", "value") VALUES ('%s', '%s')`, "duplicateDetectionTimeFrame", string(b))
						if _, err = tx.Exec(query); err != nil {
							log.Println(formatError(err, query))
						}
					}
				}
				switch v := m["email"].(type) {
				case string:
					if b, err := json.Marshal(v); err == nil {
						query = fmt.Sprintf(`INSERT INTO "options" ("key", "value") VALUES ('%s', '%s')`, "email", escapeQuotes(string(b)))
						if _, err = tx.Exec(query); err != nil {
							log.Println(formatError(err, query))
						}
					}
				}
				switch v := m["keypadBeeps"].(type) {
				case string:
					if b, err := json.Marshal(v); err == nil {
						query = fmt.Sprintf(`INSERT INTO "options" ("key", "value") VALUES ('%s', '%s')`, "keypadBeeps", string(b))
						if _, err = tx.Exec(query); err != nil {
							log.Println(formatError(err, query))
						}
					}
				}
				switch v := m["maxClients"].(type) {
				case float64:
					if b, err := json.Marshal(v); err == nil {
						query = fmt.Sprintf(`INSERT INTO "options" ("key", "value") VALUES ('%s', '%s')`, "maxClients", string(b))
						if _, err = tx.Exec(query); err != nil {
							log.Println(formatError(err, query))
						}
					}
				}
				switch v := m["playbackGoesLive"].(type) {
				case bool:
					if b, err := json.Marshal(v); err == nil {
						query = fmt.Sprintf(`INSERT INTO "options" ("key", "value") VALUES ('%s', '%s')`, "playbackGoesLive", string(b))
						if _, err = tx.Exec(query); err != nil {
							log.Println(formatError(err, query))
						}
					}
				}
				switch v := m["pruneDays"].(type) {
				case float64:
					if b, err := json.Marshal(v); err == nil {
						query = fmt.Sprintf(`INSERT INTO "options" ("key", "value") VALUES ('%s', '%s')`, "pruneDays", string(b))
						if _, err = tx.Exec(query); err != nil {
							log.Println(formatError(err, query))
						}
					}
				}
				switch v := m["showListenersCount"].(type) {
				case bool:
					if b, err := json.Marshal(v); err == nil {
						query = fmt.Sprintf(`INSERT INTO "options" ("key", "value") VALUES ('%s', '%s')`, "showListenersCount", string(b))
						if _, err = tx.Exec(query); err != nil {
							log.Println(formatError(err, query))
						}
					}
				}
				switch v := m["sortTalkgroups"].(type) {
				case bool:
					if b, err := json.Marshal(v); err == nil {
						query = fmt.Sprintf(`INSERT INTO "options" ("key", "value") VALUES ('%s', '%s')`, "sortTalkgroups", string(b))
						if _, err = tx.Exec(query); err != nil {
							log.Println(formatError(err, query))
						}
					}
				}
				switch v := m["time12hFormat"].(type) {
				case bool:
					if b, err := json.Marshal(v); err == nil {
						query = fmt.Sprintf(`INSERT INTO "options" ("key", "value") VALUES ('%s', '%s')`, "time12hFormat", string(b))
						if _, err = tx.Exec(query); err != nil {
							log.Println(formatError(err, query))
						}
					}
				}
			}

		} else {
			query = fmt.Sprintf(`INSERT INTO "options" ("key", "value") VALUES ('%s', '%s')`, escapeQuotes(key.String), escapeQuotes(value.String))
			if _, err = tx.Exec(query); err != nil {
				log.Println(formatError(err, query))
			}
		}
	}

	rows.Close()

	query = `DROP TABLE "rdioScannerConfigs"`
	if _, err = tx.Exec(query); err != nil {
		log.Println(formatError(err, query))
	}

	if err = tx.Commit(); err != nil {
		tx.Rollback()
		return formatError(err, "")
	}

	return nil
}

func migrateSystems(db *Database) error {
	var (
		err   error
		query string
		rows  *sql.Rows
		tx    *sql.Tx

		autoPopulate sql.NullBool
		blacklists   sql.NullString
		label        sql.NullString
		order        sql.NullInt32
		systemId     sql.NullInt64
		systemRef    sql.NullInt32
	)

	formatError := errorFormatter("migration", "migrateSystems")

	if _, err = db.Exec(`SELECT COUNT(*) FROM "rdioScannerSystems"`); err != nil {
		return nil
	}

	log.Println("migrating systems...")

	if tx, err = db.Sql.Begin(); err != nil {
		return formatError(err, "")
	}

	query = `SELECT "_id", "autoPopulate", "blacklists", "id", "label", "order" FROM "rdioScannerSystems"`
	if rows, err = tx.Query(query); err != nil {
		tx.Rollback()
		return formatError(err, query)
	}

	for rows.Next() {
		system := NewSystem()

		if err = rows.Scan(&systemId, &autoPopulate, &blacklists, &systemRef, &label, &order); err != nil {
			continue
		}

		if systemId.Valid {
			system.Id = uint64(systemId.Int64)
		} else {
			continue
		}

		if autoPopulate.Valid {
			system.AutoPopulate = autoPopulate.Bool
		}

		if blacklists.Valid {
			system.Blacklists = Blacklists(strings.ReplaceAll(strings.ReplaceAll(blacklists.String, "[", ""), "]", ""))
		}

		if label.Valid {
			system.Label = escapeQuotes(label.String)
		}

		if order.Valid {
			system.Order = uint(order.Int32)
		}

		if systemRef.Valid {
			system.SystemRef = uint(systemRef.Int32)
		}

		query = fmt.Sprintf(`INSERT INTO "systems" ("systemId", "autoPopulate", "blacklists", "label", "order", "systemRef") VALUES (%d, %t, '%s', '%s', %d, %d)`, system.Id, system.AutoPopulate, system.Blacklists, system.Label, system.Order, system.SystemRef)
		if _, err = tx.Exec(query); err != nil {
			log.Println(formatError(err, query))
		}
	}

	rows.Close()

	query = `DROP TABLE "rdioScannerSystems"`
	if _, err = tx.Exec(query); err != nil {
		log.Println(formatError(err, query))
	}

	if err = tx.Commit(); err != nil {
		tx.Rollback()
		return formatError(err, "")
	}

	return nil
}

func migrateTags(db *Database) error {
	var (
		err   error
		query string
		rows  *sql.Rows
		tx    *sql.Tx

		label sql.NullString
		tags  = []*Tag{}
		tagId sql.NullInt32
	)

	formatError := errorFormatter("migration", "migrateTags")

	if _, err = db.Exec(`SELECT COUNT(*) FROM "rdioScannerTags"`); err != nil {
		return nil
	}

	log.Println("migrating tags...")

	if tx, err = db.Sql.Begin(); err != nil {
		return formatError(err, "")
	}

	query = `SELECT "_id", "label" FROM "rdioScannerTags"`
	if rows, err = tx.Query(query); err != nil {
		tx.Rollback()
		return formatError(err, query)
	}

	for rows.Next() {
		tag := NewTag()

		if err = rows.Scan(&tagId, &label); err != nil {
			continue
		}

		if tagId.Valid {
			tag.Id = uint64(tagId.Int32)
		} else {
			continue
		}

		if label.Valid {
			tag.Label = escapeQuotes(label.String)
		}

		tags = append(tags, tag)
	}

	rows.Close()

	sort.Slice(tags, func(i int, j int) bool {
		return tags[i].Label < tags[j].Label
	})

	for i, tag := range tags {
		tag.Order = uint(i + 1)

		query = fmt.Sprintf(`INSERT INTO "tags" ("tagId", "label", "order") VALUES (%d, '%s', %d)`, tag.Id, tag.Label, tag.Order)
		if _, err = tx.Exec(query); err != nil {
			log.Println(formatError(err, query))
		}
	}

	query = `DROP TABLE "rdioScannerTags"`
	if _, err = tx.Exec(query); err != nil {
		log.Println(formatError(err, query))
	}

	if err = tx.Commit(); err != nil {
		tx.Rollback()
		return formatError(err, "")
	}

	return nil
}

func migrateTalkgroups(db *Database) error {
	var (
		err   error
		query string
		rows  *sql.Rows
		tx    *sql.Tx

		systems = map[int64]int64{}

		frequency    sql.NullInt32
		groupId      sql.NullInt64
		label        sql.NullString
		name         sql.NullString
		order        sql.NullInt32
		systemId     sql.NullInt64
		tagId        sql.NullInt64
		talkgroupId  sql.NullInt64
		talkgroupRef sql.NullInt32
	)

	formatError := errorFormatter("migration", "migrateTalkgroups")

	if _, err = db.Exec(`SELECT COUNT(*) FROM "rdioScannerTalkgroups"`); err != nil {
		return nil
	}

	log.Println("migrating talkgroups...")

	query = `SELECT "systemId", "systemRef" FROM "systems"`
	if rows, err = db.Sql.Query(query); err != nil {
		return formatError(err, query)
	}

	for rows.Next() {
		if err = rows.Scan(&systemId, &talkgroupRef); err != nil {
			continue
		}

		if systemId.Valid && talkgroupRef.Valid {
			systems[int64(talkgroupRef.Int32)] = systemId.Int64
		}
	}

	rows.Close()

	if tx, err = db.Sql.Begin(); err != nil {
		return formatError(err, "")
	}

	query = `SELECT "_id", "frequency", "groupId", "id", "label", "name", "order", "systemId", "tagId" FROM "rdioScannerTalkgroups"`
	if rows, err = tx.Query(query); err != nil {
		tx.Rollback()
		return formatError(err, query)
	}

	for rows.Next() {
		talkgroup := NewTalkgroup()

		if err = rows.Scan(&talkgroupId, &frequency, &groupId, &talkgroupRef, &label, &name, &order, &systemId, &tagId); err != nil {
			continue
		}

		if talkgroupId.Valid {
			talkgroup.Id = uint64(talkgroupId.Int64)
		} else {
			continue
		}

		if frequency.Valid {
			talkgroup.Frequency = uint(frequency.Int32)
		}

		if groupId.Valid {
			talkgroup.GroupIds = []uint64{uint64(groupId.Int64)}
		}

		if label.Valid {
			talkgroup.Label = escapeQuotes(label.String)
		}

		if name.Valid {
			talkgroup.Name = escapeQuotes(name.String)
		}

		if order.Valid {
			talkgroup.Order = uint(order.Int32)
		}

		if !systemId.Valid || systems[systemId.Int64] == 0 {
			continue
		}

		if talkgroupRef.Valid {
			talkgroup.TalkgroupRef = uint(talkgroupRef.Int32)
		}

		if tagId.Valid {
			talkgroup.TagId = uint64(tagId.Int64)
		}

		query = fmt.Sprintf(`INSERT INTO "talkgroups" ("talkgroupId", "frequency", "label", "name", "order", "systemId", "tagId", "talkgroupRef") VALUES (%d, %d, '%s', '%s', %d, %d, %d, %d)`, talkgroup.Id, talkgroup.Frequency, talkgroup.Label, talkgroup.Name, talkgroup.Order, systems[systemId.Int64], talkgroup.TagId, talkgroup.TalkgroupRef)
		if _, err = tx.Exec(query); err == nil {
			query = fmt.Sprintf(`INSERT INTO "talkgroupGroups" ("groupId", "talkgroupId") VALUES (%d, %d)`, talkgroup.GroupIds[0], talkgroup.Id)
			if _, err = tx.Exec(query); err != nil {
				log.Println(formatError(err, query))
			}

		} else {
			log.Println(formatError(err, query))
		}
	}

	rows.Close()

	query = `DROP TABLE "rdioScannerTalkgroups"`
	if _, err = tx.Exec(query); err != nil {
		log.Println(formatError(err, query))
	}

	if err = tx.Commit(); err != nil {
		tx.Rollback()
		return formatError(err, "")
	}

	return nil
}

func migrateUnits(db *Database) error {
	var (
		err   error
		query string
		rows  *sql.Rows
		tx    *sql.Tx

		systems = map[int32]int32{}

		label    sql.NullString
		order    sql.NullInt32
		systemId sql.NullInt32
		unitId   sql.NullInt64
		unitRef  sql.NullInt32
	)

	formatError := errorFormatter("migration", "migrateUnits")

	if _, err = db.Exec(`SELECT COUNT(*) FROM "rdioScannerUnits"`); err != nil {
		return nil
	}

	log.Println("migrating units...")

	query = `SELECT "systemId", "systemRef" FROM "systems"`
	if rows, err = db.Sql.Query(query); err != nil {
		return formatError(err, query)
	}

	for rows.Next() {
		if err = rows.Scan(&systemId, &unitRef); err != nil {
			continue
		}

		if systemId.Valid && unitRef.Valid {
			systems[unitRef.Int32] = systemId.Int32
		}
	}

	rows.Close()

	if tx, err = db.Sql.Begin(); err != nil {
		return formatError(err, "")
	}

	query = `SELECT "_id", "id", "label", "order", "systemId" FROM "rdioScannerUnits"`
	if rows, err = tx.Query(query); err != nil {
		tx.Rollback()
		return formatError(err, query)
	}

	for rows.Next() {
		unit := NewUnit()

		if err = rows.Scan(&unitId, &unitRef, &label, &order, &systemId); err != nil {
			continue
		}

		if !unitId.Valid {
			continue
		}

		if !systemId.Valid || systems[systemId.Int32] == 0 {
			continue
		}

		if label.Valid {
			unit.Label = escapeQuotes(label.String)
		}

		if order.Valid {
			unit.Order = uint(order.Int32)
		}

		if unitRef.Valid {
			unit.UnitRef = uint(unitRef.Int32)
		}

		query = fmt.Sprintf(`INSERT INTO "units" ("unitId", "label", "order", "systemId", "unitRef") VALUES (%d, '%s', %d, %d, %d)`, unitId.Int64, unit.Label, unit.Order, systems[systemId.Int32], unit.Id)
		if _, err = tx.Exec(query); err != nil {
			log.Println(formatError(err, query))
		}
	}

	rows.Close()

	query = `DROP TABLE "rdioScannerUnits"`
	if _, err = tx.Exec(query); err != nil {
		log.Println(formatError(err, query))
	}

	if err = tx.Commit(); err != nil {
		tx.Rollback()
		return formatError(err, "")
	}

	return nil
}

func migrateUsers(db *Database) error {
	// Check if users table already exists
	var count int
	err := db.Sql.QueryRow(`SELECT COUNT(*) FROM "users"`).Scan(&count)
	if err != nil {
		// Table doesn't exist, will be created by schema migration
		return nil
	}

	// Check if new columns exist and add them if they don't
	columns := []struct {
		name       string
		definition string
	}{
		{"firstName", `text NOT NULL DEFAULT ''`},
		{"lastName", `text NOT NULL DEFAULT ''`},
		{"zipCode", `text NOT NULL DEFAULT ''`},
		{"settings", `text NOT NULL DEFAULT ''`},
		{"userGroupId", `bigint NOT NULL DEFAULT 0`},
		{"isGroupAdmin", `boolean NOT NULL DEFAULT false`},
		{"resetCode", `text DEFAULT ''`},
		{"resetCodeExpires", `bigint DEFAULT 0`},
	}

	changesMade := false
	for _, col := range columns {
		// Check if column exists using information_schema
		var exists bool
		var err error

		err = db.Sql.QueryRow(`SELECT EXISTS (
			SELECT 1 FROM information_schema.columns 
			WHERE table_name = 'users' 
				AND table_schema = current_schema()
				AND column_name = $1
		)`, col.name).Scan(&exists)

		if err != nil {
			log.Printf("Warning: Could not check if column %s exists: %v", col.name, err)
			continue
		}

		if !exists {
			if !changesMade {
				log.Println("migrating users table...")
				changesMade = true
			}
			log.Printf("Adding column %s to users table...", col.name)
			alterQuery := fmt.Sprintf(`ALTER TABLE "users" ADD COLUMN "%s" %s`, col.name, col.definition)
			_, err := db.Exec(alterQuery)
			if err != nil {
				// Check if error is "column already exists" - this is OK
				if strings.Contains(err.Error(), "already exists") || strings.Contains(err.Error(), "duplicate column") {
					// Column was added between check and ALTER, which is fine
				} else {
					log.Printf("Error adding column %s: %v", col.name, err)
					return fmt.Errorf("failed to add column %s: %v", col.name, err)
				}
			} else {
				log.Printf("Successfully added column %s", col.name)
			}
		}
	}

	return nil
}

func migrateUserPins(db *Database) error {
	// Ensure users table exists
	if _, err := db.Exec(`SELECT 1 FROM "users" LIMIT 1`); err != nil {
		return nil
	}

	addColumnQueries := []string{
		`ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "pin" TEXT DEFAULT ''`,
		`ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "pinExpiresAt" BIGINT DEFAULT 0`,
		`ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "connectionLimit" INTEGER DEFAULT 0`,
		`ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "talkgroups" TEXT DEFAULT ''`,
	}

	for _, query := range addColumnQueries {
		if _, err := db.Exec(query); err != nil {
			errStr := strings.ToLower(err.Error())
			if !strings.Contains(errStr, "duplicate") && !strings.Contains(errStr, "exists") {
				log.Printf("DEBUG: Unable to execute migration query (%s): %v", query, err)
			}
		}
	}

	// Ensure connectionLimit defaults to 0 where NULL
	if _, err := db.Exec(`UPDATE "users" SET "connectionLimit" = 0 WHERE "connectionLimit" IS NULL`); err != nil {
		log.Printf("DEBUG: Unable to normalise connectionLimit column: %v", err)
	}
	if _, err := db.Exec(`UPDATE "users" SET "pinExpiresAt" = 0 WHERE "pinExpiresAt" IS NULL`); err != nil {
		log.Printf("DEBUG: Unable to normalise pinExpiresAt column: %v", err)
	}

	// Attempt to create unique index on pin column
	indexQuery := `CREATE UNIQUE INDEX IF NOT EXISTS "users_pin_idx" ON "users" ("pin")`
	if _, err := db.Exec(indexQuery); err != nil {
		errStr := strings.ToLower(err.Error())
		if !strings.Contains(errStr, "exists") && !strings.Contains(errStr, "duplicate") {
			log.Printf("DEBUG: Unable to create users_pin_idx: %v", err)
		}
	}

	// Drop legacy accesses table if it still exists
	if _, err := db.Exec(`DROP TABLE IF EXISTS "accesses"`); err != nil {
		log.Printf("DEBUG: Unable to drop legacy accesses table: %v", err)
	}

	// Load existing pins to make sure we don't duplicate values
	existingPins := map[string]struct{}{}
	rows, err := db.Sql.Query(`SELECT "pin" FROM "users" WHERE "pin" IS NOT NULL AND "pin" <> ''`)
	if err == nil {
		for rows.Next() {
			var pin sql.NullString
			if err := rows.Scan(&pin); err == nil && pin.Valid {
				existingPins[pin.String] = struct{}{}
			}
		}
		rows.Close()
	}

	rows, err = db.Sql.Query(`SELECT "userId", "pin" FROM "users"`)
	if err != nil {
		return fmt.Errorf("migrateUserPins select users: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			userId uint64
			pin    sql.NullString
		)
		if err := rows.Scan(&userId, &pin); err != nil {
			continue
		}

		if pin.Valid && pin.String != "" {
			existingPins[pin.String] = struct{}{}
			continue
		}

		newPin, genErr := generateUserPin()
		if genErr != nil {
			return fmt.Errorf("unable to generate user pin: %w", genErr)
		}
		for {
			if _, ok := existingPins[newPin]; !ok {
				break
			}
			newPin, genErr = generateUserPin()
			if genErr != nil {
				return fmt.Errorf("unable to generate unique user pin: %w", genErr)
			}
		}

		existingPins[newPin] = struct{}{}
		updateQuery := fmt.Sprintf(`UPDATE "users" SET "pin" = '%s' WHERE "userId" = %d`, escapeQuotes(newPin), userId)
		if _, err := db.Exec(updateQuery); err != nil {
			log.Printf("DEBUG: Unable to update user %d with generated pin: %v", userId, err)
		}
	}

	return nil
}

// migrateAlerts adds alerts table and related columns
func migrateAlerts(db *Database) error {
	// Add toneSetId column if it doesn't exist
	query := `ALTER TABLE "alerts" ADD COLUMN IF NOT EXISTS "toneSetId" text NOT NULL DEFAULT ''`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note: %v", err)
	}

	// Create index on createdAt if it doesn't exist
	query = `CREATE INDEX IF NOT EXISTS "alerts_created_idx" ON "alerts" ("createdAt")`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note: %v", err)
	}
	return nil
}

// migrateAlertPreferences adds userAlertPreferences table and related columns
func migrateAlertPreferences(db *Database) error {

	query := `ALTER TABLE "userAlertPreferences" ADD COLUMN IF NOT EXISTS "toneSetIds" text NOT NULL DEFAULT '[]'`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note: %v", err)
	}
	return nil
}

// migrateToneDetection adds tone detection columns to talkgroups and calls tables
func migrateToneDetection(db *Database) error {

	// Add columns to talkgroups if they don't exist
	queries := []string{
		`ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "toneDetectionEnabled" boolean NOT NULL DEFAULT false`,
		`ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "toneSets" text NOT NULL DEFAULT '[]'`,
		`ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "excludeFromPreferredSite" boolean NOT NULL DEFAULT false`,
	}
	for _, query := range queries {
		if _, err := db.Exec(query); err != nil {
			// Column might already exist, that's okay
			log.Printf("migration note: %v", err)
		}
	}

	// Add noAudioAlertsEnabled column to systems table
	queries = []string{
		`ALTER TABLE "systems" ADD COLUMN IF NOT EXISTS "noAudioAlertsEnabled" boolean NOT NULL DEFAULT true`,
		`ALTER TABLE "systems" ADD COLUMN IF NOT EXISTS "noAudioThresholdMinutes" integer NOT NULL DEFAULT 30`,
	}
	for _, query := range queries {
		if _, err := db.Exec(query); err != nil {
			// Column might already exist, that's okay
			log.Printf("migration note: %v", err)
		}
	}

	// Add columns to calls if they don't exist
	queries = []string{
		`ALTER TABLE "calls" ADD COLUMN IF NOT EXISTS "toneSequence" text NOT NULL DEFAULT '{}'`,
		`ALTER TABLE "calls" ADD COLUMN IF NOT EXISTS "hasTones" boolean NOT NULL DEFAULT false`,
		`ALTER TABLE "calls" ADD COLUMN IF NOT EXISTS "transcript" text NOT NULL DEFAULT ''`,
		`ALTER TABLE "calls" ADD COLUMN IF NOT EXISTS "transcriptConfidence" real NOT NULL DEFAULT 0.0`,
		`ALTER TABLE "calls" ADD COLUMN IF NOT EXISTS "transcriptionStatus" text NOT NULL DEFAULT 'pending'`,
		`ALTER TABLE "calls" ADD COLUMN IF NOT EXISTS "transcriptionFailureReason" text NOT NULL DEFAULT ''`,
	}
	for _, query := range queries {
		if _, err := db.Exec(query); err != nil {
			// Column might already exist, that's okay
			log.Printf("migration note: %v", err)
		}
	}

	return nil
}

// migrateUserGroupsMaxUsers adds maxUsers column to userGroups table
func migrateUserGroupsMaxUsers(db *Database) error {
	query := `ALTER TABLE "userGroups" ADD COLUMN IF NOT EXISTS "maxUsers" integer NOT NULL DEFAULT 0`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note: %v", err)
	}
	return nil
}

// migrateUserAlertPushPreferences adds per-user push subscription flags for no-audio health alerts.
func migrateUserAlertPushPreferences(db *Database) error {
	queries := []string{
		`ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "pushSystemNoAudioAlerts" boolean NOT NULL DEFAULT false`,
		`ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "pushApiKeyNoAudioAlerts" boolean NOT NULL DEFAULT false`,
		`ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "systemNoAudioAlertSystems" text NOT NULL DEFAULT ''`,
		`ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "apiKeyNoAudioAlertApiKeys" text NOT NULL DEFAULT ''`,
	}
	for _, query := range queries {
		if _, err := db.Exec(query); err != nil {
			log.Printf("migration note (user alert push preferences): %v", err)
		}
	}
	return nil
}

// migrateSystemAdmins adds systemAdmin column to users table and creates systemAlerts table
func migrateSystemAdmins(db *Database) error {
	// Add systemAdmin column to users table
	query := `ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "systemAdmin" boolean NOT NULL DEFAULT false`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note (add systemAdmin): %v", err)
	}

	// Create systemAlerts table
	query = `CREATE TABLE IF NOT EXISTS "systemAlerts" (
		"alertId" bigserial NOT NULL PRIMARY KEY,
		"alertType" text NOT NULL,
		"severity" text NOT NULL DEFAULT 'info',
		"title" text NOT NULL,
		"message" text NOT NULL,
		"data" text NOT NULL DEFAULT '{}',
		"createdAt" bigint NOT NULL,
		"createdBy" bigint,
		"dismissed" boolean NOT NULL DEFAULT false,
		CONSTRAINT "systemAlerts_createdBy_fkey" FOREIGN KEY ("createdBy") REFERENCES "users" ("userId") ON DELETE SET NULL
	)`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note (create systemAlerts): %v", err)
	}

	// Create index for quick lookups
	query = `CREATE INDEX IF NOT EXISTS "systemAlerts_createdAt_idx" ON "systemAlerts" ("createdAt" DESC)`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note (create index): %v", err)
	}

	return nil
}

// migrateRegistrationCodesCreatedBy makes createdBy nullable to allow system admin-created codes
func migrateRegistrationCodesCreatedBy(db *Database) error {
	// First drop the foreign key constraint
	query := `ALTER TABLE "registrationCodes" DROP CONSTRAINT IF EXISTS "registrationCodes_createdBy_fkey"`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note (dropping constraint): %v", err)
	}

	// Make column nullable
	query = `ALTER TABLE "registrationCodes" ALTER COLUMN "createdBy" DROP NOT NULL`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note (making nullable): %v", err)
	}

	// Re-add foreign key constraint with ON DELETE SET NULL
	query = `ALTER TABLE "registrationCodes" ADD CONSTRAINT "registrationCodes_createdBy_fkey" 
	         FOREIGN KEY ("createdBy") REFERENCES "users" ("userId") ON DELETE SET NULL ON UPDATE CASCADE`
	if _, err := db.Exec(query); err != nil {
		// Constraint might already exist, that's okay
		if !strings.Contains(err.Error(), "already exists") {
			log.Printf("migration note (adding constraint): %v", err)
		}
	}
	return nil
}

// migrateUserInvitationsInvitedBy makes invitedBy nullable to allow system admin-created invitations
func migrateUserInvitationsInvitedBy(db *Database) error {
	// First drop the foreign key constraint
	query := `ALTER TABLE "userInvitations" DROP CONSTRAINT IF EXISTS "userInvitations_invitedBy_fkey"`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note (dropping constraint): %v", err)
	}

	// Make column nullable
	query = `ALTER TABLE "userInvitations" ALTER COLUMN "invitedBy" DROP NOT NULL`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note (making nullable): %v", err)
	}

	// Re-add foreign key constraint with ON DELETE SET NULL
	query = `ALTER TABLE "userInvitations" ADD CONSTRAINT "userInvitations_invitedBy_fkey" 
	         FOREIGN KEY ("invitedBy") REFERENCES "users" ("userId") ON DELETE SET NULL ON UPDATE CASCADE`
	if _, err := db.Exec(query); err != nil {
		// Constraint might already exist, that's okay
		if !strings.Contains(err.Error(), "already exists") {
			log.Printf("migration note (adding constraint): %v", err)
		}
	}

	return nil
}

// migrateUserGroupsAllowAddExistingUsers adds allowAddExistingUsers column to userGroups table
func migrateUserGroupsAllowAddExistingUsers(db *Database) error {
	query := `ALTER TABLE "userGroups" ADD COLUMN IF NOT EXISTS "allowAddExistingUsers" boolean NOT NULL DEFAULT false`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note: %v", err)
	}
	return nil
}

// migrateUserGroupsBillingFields adds stripePriceId and billingMode columns to userGroups table
func migrateUserGroupsBillingFields(db *Database) error {
	queries := []string{
		`ALTER TABLE "userGroups" ADD COLUMN IF NOT EXISTS "stripePriceId" text NOT NULL DEFAULT ''`,
		`ALTER TABLE "userGroups" ADD COLUMN IF NOT EXISTS "billingMode" text NOT NULL DEFAULT 'all_users'`,
	}
	for _, query := range queries {
		if _, err := db.Exec(query); err != nil {
			log.Printf("migration note: %v", err)
		}
	}
	return nil
}

// migrateUserAccountExpiresAt adds accountExpiresAt column to users table
func migrateUserAccountExpiresAt(db *Database) error {
	query := `ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "accountExpiresAt" bigint NOT NULL DEFAULT 0`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note: %v", err)
	}
	return nil
}

// migrateUserMobileSetupToken adds one-time mobile app sign-in link columns
func migrateUserMobileSetupToken(db *Database) error {
	queries := []string{
		`ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "mobileSetupTokenHash" TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "mobileSetupTokenExpires" BIGINT NOT NULL DEFAULT 0`,
	}
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			errStr := strings.ToLower(err.Error())
			if !strings.Contains(errStr, "duplicate") && !strings.Contains(errStr, "exists") {
				return fmt.Errorf("migrateUserMobileSetupToken: %w", err)
			}
		}
	}
	return nil
}

// migrateUserMobileWelcomeEmailSent records whether the one-time mobile welcome email was already sent.
func migrateUserMobileWelcomeEmailSent(db *Database) error {
	query := `ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "mobileWelcomeEmailSent" boolean NOT NULL DEFAULT false`
	if _, err := db.Exec(query); err != nil {
		errStr := strings.ToLower(err.Error())
		if !strings.Contains(errStr, "duplicate") && !strings.Contains(errStr, "exists") {
			return fmt.Errorf("migrateUserMobileWelcomeEmailSent: %w", err)
		}
	}
	return nil
}

// migrateUserForcePasswordReset adds forcePasswordReset column to users table
func migrateUserForcePasswordReset(db *Database) error {
	query := `ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "forcePasswordReset" boolean NOT NULL DEFAULT false`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note: %v", err)
	}
	return nil
}

// migrateUserSuspended adds suspended column to users table
func migrateUserSuspended(db *Database) error {
	query := `ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "suspended" boolean NOT NULL DEFAULT false`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note: %v", err)
	}
	return nil
}

// migrateUserGroupIds adds the userGroupIds column (JSON array of all groups a
// user belongs to) and backfills existing single-group users to [userGroupId].
func migrateUserGroupIds(db *Database) error {
	queries := []string{
		`ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "userGroupIds" text NOT NULL DEFAULT ''`,
		// Backfill: users with a primary group but no membership array get [primary].
		`UPDATE "users" SET "userGroupIds" = '[' || "userGroupId" || ']'
			WHERE ("userGroupIds" IS NULL OR "userGroupIds" = '') AND "userGroupId" > 0`,
	}
	for _, query := range queries {
		if _, err := db.Exec(query); err != nil {
			log.Printf("migration note: %v", err)
		}
	}
	return nil
}

// migrateUserGroupsPricingOptions adds pricingOptions column to userGroups table
func migrateUserGroupsPricingOptions(db *Database) error {
	query := `ALTER TABLE "userGroups" ADD COLUMN IF NOT EXISTS "pricingOptions" text NOT NULL DEFAULT ''`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note: %v", err)
	}
	return nil
}

// migrateUserGroupsCollectSalesTax adds collectSalesTax column to userGroups table
func migrateUserGroupsCollectSalesTax(db *Database) error {
	query := `ALTER TABLE "userGroups" ADD COLUMN IF NOT EXISTS "collectSalesTax" boolean NOT NULL DEFAULT false`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note: %v", err)
	}
	return nil
}

// migrateUserGroupsTaxMode adds taxMode and stripeTaxRateId columns to userGroups table
// and migrates existing collectSalesTax=true rows to taxMode='automatic'
func migrateUserGroupsTaxMode(db *Database) error {
	queries := []string{
		`ALTER TABLE "userGroups" ADD COLUMN IF NOT EXISTS "taxMode" text NOT NULL DEFAULT 'none'`,
		`ALTER TABLE "userGroups" ADD COLUMN IF NOT EXISTS "stripeTaxRateId" text NOT NULL DEFAULT ''`,
		// Migrate any existing groups that had collectSalesTax=true → taxMode='automatic'
		`UPDATE "userGroups" SET "taxMode" = 'automatic' WHERE "collectSalesTax" = true AND "taxMode" = 'none'`,
	}
	for _, query := range queries {
		if _, err := db.Exec(query); err != nil {
			log.Printf("migration note: %v", err)
		}
	}
	return nil
}

// migrateTransferRequestsApprovalTokens adds approval token columns to transferRequests table
func migrateTransferRequestsApprovalTokens(db *Database) error {
	// Check if transferRequests table exists
	if _, err := db.Exec(`SELECT 1 FROM "transferRequests" LIMIT 1`); err != nil {
		return nil // Table doesn't exist yet, schema will create it with columns
	}

	queries := []string{
		`ALTER TABLE "transferRequests" ADD COLUMN IF NOT EXISTS "approvalToken" text NOT NULL DEFAULT ''`,
		`ALTER TABLE "transferRequests" ADD COLUMN IF NOT EXISTS "approvalTokenExpiresAt" bigint NOT NULL DEFAULT 0`,
		`ALTER TABLE "transferRequests" ADD COLUMN IF NOT EXISTS "approvalTokenUsed" boolean NOT NULL DEFAULT false`,
	}
	for _, query := range queries {
		if _, err := db.Exec(query); err != nil {
			log.Printf("migration note: %v", err)
		}
	}
	return nil
}

// migrateCallsPerformanceIndexes adds performance indexes for system-only and system+talkgroup queries ordered by timestamp
// This matches the v6 migration20250101000000 optimization, using v6's migration system
func migrateCallsPerformanceIndexes(db *Database) error {
	var queries []string
	verbose := true // Migration table is already prepared in migrate()

	// Add indexes to optimize query performance for different filter patterns
	// This migration adds indexes to speed up queries when filtering by system and/or talkgroup
	//
	// Existing indexes:
	// - (systemId, siteRef, talkgroupId, timestamp) - good for queries with siteRef
	// - (systemRef, talkgroupRef, timestamp) - good for ref-based queries
	//
	// New indexes being added:
	// - (systemId, timestamp) - critical for system-only filters ordered by date
	// - (systemId, talkgroupId, timestamp) - critical for system+talkgroup filters ordered by date
	//
	// Note: Indexes automatically apply to ALL data in the table - both existing rows and all future inserts.
	// PostgreSQL will build the index from existing data when created, then automatically maintain
	// it for all new call data as it's inserted.

	queries = []string{
		// Index for system-only queries with date ordering
		`CREATE INDEX IF NOT EXISTS "calls_system_timestamp_idx" ON "calls" ("systemId", "timestamp")`,
		// Index for system+talkgroup queries with date ordering
		`CREATE INDEX IF NOT EXISTS "calls_system_talkgroup_timestamp_idx" ON "calls" ("systemId", "talkgroupId", "timestamp")`,
	}

	return db.migrateWithSchema("20250101000000-optimize-search-performance", queries, verbose)
}

// migrateCallUnitsIndex adds index on callUnits table for fast lookup by callId
// This dramatically speeds up search queries that fetch the source (unitRef) for each call
// Before: 23 seconds (full table scan of 4.5M rows, 201 times)
// After: 55ms (index lookup)
func migrateCallUnitsIndex(db *Database) error {
	queries := []string{
		`CREATE INDEX IF NOT EXISTS "callUnits_callId_idx" ON "callUnits" ("callId", "offset")`,
	}
	return db.migrateWithSchema("20250127000000-callunits-callid-index", queries, true)
}

// migrateTagsGroupsUniqueLabels adds unique constraints on the label column for tags and groups tables
// This prevents duplicate tag/group labels from being created during concurrent operations
func migrateTagsGroupsUniqueLabels(db *Database, verbose bool) error {
	var (
		count int
		err   error
		query string
	)

	formatError := errorFormatter("migration", "migrateTagsGroupsUniqueLabels")

	// Check if migration has already been applied
	query = `SELECT COUNT(*) FROM "rdioScannerMeta" WHERE "name" = '20251215000000-tags-groups-unique-labels'`

	if err = db.Sql.QueryRow(query).Scan(&count); err != nil {
		return formatError(err, query)
	}

	if count > 0 {
		return nil // Already migrated
	}

	if verbose {
		log.Printf("running database migration 20251215000000-tags-groups-unique-labels")
	}

	// Clean up duplicate tags - keep the first occurrence of each label
	query = `DELETE FROM "tags" WHERE "tagId" NOT IN (
		SELECT MIN("tagId") FROM "tags" GROUP BY "label"
	)`
	if _, err = db.Exec(query); err != nil {
		return formatError(err, "removing duplicate tags")
	}

	// Clean up duplicate groups - keep the first occurrence of each label
	query = `DELETE FROM "groups" WHERE "groupId" NOT IN (
		SELECT MIN("groupId") FROM "groups" GROUP BY "label"
	)`
	if _, err = db.Exec(query); err != nil {
		return formatError(err, "removing duplicate groups")
	}

	// Now create the unique indexes
	queries := []string{
		`CREATE UNIQUE INDEX IF NOT EXISTS "tags_label_unique" ON "tags" ("label")`,
		`CREATE UNIQUE INDEX IF NOT EXISTS "groups_label_unique" ON "groups" ("label")`,
	}

	return db.migrateWithSchema("20251215000000-tags-groups-unique-labels", queries, verbose)
}

// Migration to remove alert tone columns from systems, talkgroups, tags, and groups
func migrateRemoveAlertTones(db *Database) error {
	formatError := errorFormatter("migration", "migrateRemoveAlertTones")

	// Check if migration already ran
	var count int
	if err := db.Sql.QueryRow(`SELECT COUNT(*) FROM "migrations" WHERE "id" = '20251219000000-remove-alert-tones'`).Scan(&count); err == nil && count > 0 {
		return nil
	}

	verbose := false
	if count == 0 {
		verbose = true
	}

	// Drop alert columns from systems, talkgroups, tags, and groups
	queries := []string{
		`ALTER TABLE "systems" DROP COLUMN IF EXISTS "alert"`,
		`ALTER TABLE "talkgroups" DROP COLUMN IF EXISTS "alert"`,
		`ALTER TABLE "tags" DROP COLUMN IF EXISTS "alert"`,
		`ALTER TABLE "groups" DROP COLUMN IF EXISTS "alert"`,
	}

	if len(queries) == 0 {
		// All columns already removed, just record migration
		if _, err := db.Exec(`INSERT INTO "migrations" ("id") VALUES ('20251219000000-remove-alert-tones')`); err != nil {
			return formatError(err, "recording migration")
		}
		return nil
	}

	return db.migrateWithSchema("20251219000000-remove-alert-tones", queries, verbose)
}

// Migration to remove led columns from systems, talkgroups, tags, and groups
func migrateRemoveLedColors(db *Database) error {
	formatError := errorFormatter("migration", "migrateRemoveLedColors")

	// Check if migration already ran
	var count int
	if err := db.Sql.QueryRow(`SELECT COUNT(*) FROM "migrations" WHERE "id" = '20251219000001-remove-led-colors'`).Scan(&count); err == nil && count > 0 {
		return nil
	}

	verbose := false
	if count == 0 {
		verbose = true
	}

	// Drop led columns from systems, talkgroups, tags, and groups
	queries := []string{
		`ALTER TABLE "systems" DROP COLUMN IF EXISTS "led"`,
		`ALTER TABLE "talkgroups" DROP COLUMN IF EXISTS "led"`,
		`ALTER TABLE "tags" DROP COLUMN IF EXISTS "led"`,
		`ALTER TABLE "groups" DROP COLUMN IF EXISTS "led"`,
	}

	if len(queries) == 0 {
		if _, err := db.Exec(`INSERT INTO "migrations" ("id") VALUES ('20251219000001-remove-led-colors')`); err != nil {
			return formatError(err, "recording migration")
		}
		return nil
	}

	return db.migrateWithSchema("20251219000001-remove-led-colors", queries, verbose)
}

// Migration to fix invalid user timestamps (empty strings or invalid values)
func migrateFixUserTimestamps(db *Database) error {
	formatError := errorFormatter("migration", "migrateFixUserTimestamps")

	// Check if migration already ran
	var count int
	if err := db.Sql.QueryRow(`SELECT COUNT(*) FROM "rdioScannerMeta" WHERE "name" = '20251228000000-fix-user-timestamps'`).Scan(&count); err != nil {
		return formatError(err, "checking migration status")
	}

	if count > 0 {
		return nil // Already migrated
	}

	log.Printf("running database migration 20251228000000-fix-user-timestamps")

	// Fix users with empty or invalid createdAt timestamps
	// Set to current time if empty, invalid, or 0
	currentTime := time.Now().Unix()

	// Fix createdAt: Set to current time if empty or invalid
	query := fmt.Sprintf(`UPDATE "users" SET "createdAt" = '%d' WHERE "createdAt" = '' OR "createdAt" = '0'`, currentTime)
	if _, err := db.Exec(query); err != nil {
		return formatError(err, "fixing createdAt timestamps")
	}

	// Fix lastLogin: Set to '0' if empty (0 means never logged in)
	query = `UPDATE "users" SET "lastLogin" = '0' WHERE "lastLogin" = ''`
	if _, err := db.Exec(query); err != nil {
		return formatError(err, "fixing lastLogin timestamps")
	}

	// Record migration as completed
	query = `INSERT INTO "rdioScannerMeta" ("name") VALUES ('20251228000000-fix-user-timestamps')`
	if _, err := db.Exec(query); err != nil {
		return formatError(err, "recording migration")
	}

	log.Printf("Fixed user timestamps - set createdAt to current time for %d users", currentTime)
	return nil
}

// migrateRelayListenerEmailsResync clears relayListenerEmailsInitialSyncDone so the scanner
// performs a full POST to /api/scanner-listener-emails on the next startup. One-time fix for
// upgrades where the flag was saved before emails reached the relay, or relay was unreachable.
func migrateRelayListenerEmailsResync(db *Database) error {
	const migrationName = "20260504000000-relay-listener-emails-resync"
	formatError := errorFormatter("migration", "migrateRelayListenerEmailsResync")

	var count int
	if err := db.Sql.QueryRow(`SELECT COUNT(*) FROM "rdioScannerMeta" WHERE "name" = '` + migrationName + `'`).Scan(&count); err != nil {
		return formatError(err, "checking migration status")
	}
	if count > 0 {
		return nil
	}

	log.Printf("running database migration %s", migrationName)

	res, err := db.Exec(`UPDATE "options" SET "value" = 'false' WHERE "key" = 'relayListenerEmailsInitialSyncDone'`)
	if err != nil {
		return formatError(err, "clear relayListenerEmailsInitialSyncDone")
	}
	if n, _ := res.RowsAffected(); n > 0 {
		log.Printf("relay listener emails: reset initial-sync flag for one-time full resync to relay (%d row(s))", n)
	}

	if _, err := db.Exec(`INSERT INTO "rdioScannerMeta" ("name") VALUES ('` + migrationName + `')`); err != nil {
		return formatError(err, "recording migration")
	}
	return nil
}

// migrateRelayListenerDirectoryResync clears the sync-done flag again so every scanner
// pushes its full listener directory (email + name + account status) after this upgrade.
// Startup also full-syncs every boot now; this migration covers in-place upgrades that
// keep the old process flag in options until restart.
func migrateRelayListenerDirectoryResync(db *Database) error {
	const migrationName = "20261217000000-relay-listener-directory-resync"
	formatError := errorFormatter("migration", "migrateRelayListenerDirectoryResync")

	var count int
	if err := db.Sql.QueryRow(`SELECT COUNT(*) FROM "rdioScannerMeta" WHERE "name" = '` + migrationName + `'`).Scan(&count); err != nil {
		return formatError(err, "checking migration status")
	}
	if count > 0 {
		return nil
	}

	log.Printf("running database migration %s", migrationName)

	res, err := db.Exec(`UPDATE "options" SET "value" = 'false' WHERE "key" = 'relayListenerEmailsInitialSyncDone'`)
	if err != nil {
		return formatError(err, "clear relayListenerEmailsInitialSyncDone")
	}
	if n, _ := res.RowsAffected(); n > 0 {
		log.Printf("relay listener directory: reset sync flag for full resync with names/status (%d row(s))", n)
	}

	if _, err := db.Exec(`INSERT INTO "rdioScannerMeta" ("name") VALUES ('` + migrationName + `')`); err != nil {
		return formatError(err, "recording migration")
	}
	return nil
}

// fixAutoIncrementSequences - Resets auto-increment sequences to prevent duplicate key errors
// This ensures that all sequences are set to MAX(id) + 1 for their respective tables
func fixAutoIncrementSequences(db *Database) error {
	// Only applicable to PostgreSQL (SQLite handles this automatically)
	if db.Config.DbType != DbTypePostgresql {
		return nil
	}

	// List of tables and their ID columns/sequence names that use sequences
	// Use exact table names as they appear in the database (with proper casing)
	sequences := map[string]struct {
		table    string
		idColumn string
	}{
		"apikeys":           {table: "apikeys", idColumn: "apikeyId"},
		"calls":             {table: "calls", idColumn: "callId"},
		"groups":            {table: "groups", idColumn: "groupId"},
		"systems":           {table: "systems", idColumn: "systemId"},
		"tags":              {table: "tags", idColumn: "tagId"},
		"talkgroups":        {table: "talkgroups", idColumn: "talkgroupId"},
		"users":             {table: "users", idColumn: "userId"},
		"userGroups":        {table: "userGroups", idColumn: "userGroupId"},
		"registrationCodes": {table: "registrationCodes", idColumn: "registrationCodeId"},
		"downstreams":       {table: "downstreams", idColumn: "downstreamId"},
	}

	for _, seq := range sequences {
		// First, check if this is actually a sequence-based column
		// Query to find the actual sequence name for this column
		// Use double quotes to preserve case sensitivity
		var seqName sql.NullString
		query := fmt.Sprintf(`
			SELECT pg_get_serial_sequence('"%s"', '%s')
		`, seq.table, seq.idColumn)

		if err := db.Sql.QueryRow(query).Scan(&seqName); err != nil {
			// Silently skip if sequence not found
			continue
		}

		// If no sequence found, skip (might be a regular column)
		if !seqName.Valid || seqName.String == "" {
			continue
		}

		// Get the current max ID from the table
		var maxId sql.NullInt64
		query = fmt.Sprintf(`SELECT MAX("%s") FROM "%s"`, seq.idColumn, seq.table)
		if err := db.Sql.QueryRow(query).Scan(&maxId); err != nil {
			// Silently skip if error getting max ID
			continue
		}

		// Set the sequence to max + 1 (or 1 if table is empty)
		nextVal := int64(1)
		if maxId.Valid && maxId.Int64 > 0 {
			nextVal = maxId.Int64 + 1
		}

		// Use the actual sequence name returned by pg_get_serial_sequence
		query = fmt.Sprintf(`SELECT setval('%s', %d, false)`, seqName.String, nextVal)
		if _, err := db.Exec(query); err != nil {
			// Silently skip if error resetting sequence
			continue
		}
	}

	return nil
}

// migrateDownstreamsName adds name column to downstreams table
func migrateDownstreamsName(db *Database) error {
	query := `ALTER TABLE "downstreams" ADD COLUMN IF NOT EXISTS "name" text NOT NULL DEFAULT ''`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note: %v", err)
	}
	return nil
}

func migrateTagsColor(db *Database) error {
	query := `ALTER TABLE "tags" ADD COLUMN IF NOT EXISTS "color" text NOT NULL DEFAULT ''`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note: %v", err)
	}
	return nil
}

// migrateEnhancedDuplicateDetection adds site frequency columns, downstream fields,
// and related schema used by multi-site configuration.
func migrateEnhancedDuplicateDetection(db *Database) error {
	formatError := errorFormatter("migration", "migrateEnhancedDuplicateDetection")

	log.Println("migrating enhanced duplicate detection features...")

	// Add frequencies column to sites table (JSON array of floats)
	query := `ALTER TABLE "sites" ADD COLUMN IF NOT EXISTS "frequencies" TEXT NOT NULL DEFAULT '[]'`
	if _, err := db.Exec(query); err != nil {
		return formatError(err, query)
	}

	// Add preferred flag to sites table
	query = `ALTER TABLE "sites" ADD COLUMN IF NOT EXISTS "preferred" BOOLEAN NOT NULL DEFAULT false`
	if _, err := db.Exec(query); err != nil {
		return formatError(err, query)
	}

	// Add RFSS column to sites table
	query = `ALTER TABLE "sites" ADD COLUMN IF NOT EXISTS "rfss" INTEGER NOT NULL DEFAULT 0`
	if _, err := db.Exec(query); err != nil {
		return formatError(err, query)
	}

	// Change siteRef from INTEGER to TEXT to preserve leading zeros (e.g., "001", "021")
	// SQLite doesn't support ALTER COLUMN TYPE directly, so we need to:
	// 1. Add a new column
	// 2. Copy data
	// 3. Drop old column
	// 4. Rename new column
	query = `ALTER TABLE "sites" ADD COLUMN IF NOT EXISTS "siteRef_new" TEXT NOT NULL DEFAULT ''`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note: %v", err)
	}

	// Copy existing siteRef values to new column (convert numbers to strings)
	query = `UPDATE "sites" SET "siteRef_new" = CAST("siteRef" AS TEXT) WHERE "siteRef_new" = ''`
	if _, tmpErr := db.Exec(query); tmpErr != nil {
		log.Printf("migration note: %v", tmpErr)
	}

	// Check if we need to do the column swap
	var oldColExists bool
	tmpErr := db.Sql.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('sites') WHERE name='siteRef' AND type != 'TEXT'`).Scan(&oldColExists)
	if tmpErr == nil && oldColExists {
		// Drop old siteRef column (only if it's not TEXT yet)
		// Note: This requires SQLite 3.35.0+ for DROP COLUMN support
		query = `ALTER TABLE "sites" DROP COLUMN "siteRef"`
		if _, err := db.Exec(query); err != nil {
			log.Printf("migration note: could not drop old siteRef column (SQLite version may be too old): %v", err)
			log.Printf("migration note: keeping both columns - please manually update your database")
		} else {
			// Rename new column to siteRef
			query = `ALTER TABLE "sites" RENAME COLUMN "siteRef_new" TO "siteRef"`
			if _, err := db.Exec(query); err != nil {
				log.Printf("migration note: %v", err)
			}
		}
	}

	// Add preferredApiKeyId to systems table
	query = `ALTER TABLE "systems" ADD COLUMN IF NOT EXISTS "preferredApiKeyId" INTEGER`
	if _, err := db.Exec(query); err != nil {
		return formatError(err, query)
	}

	// Add preferredApiKeyId to talkgroups table
	query = `ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "preferredApiKeyId" INTEGER`
	if _, err := db.Exec(query); err != nil {
		return formatError(err, query)
	}

	// Add per-channel ThinLine 911 downstream columns to talkgroups table
	query = `ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "toneDownstreamEnabled" boolean NOT NULL DEFAULT false`
	if _, err := db.Exec(query); err != nil {
		return formatError(err, query)
	}
	query = `ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "toneDownstreamURL" text NOT NULL DEFAULT ''`
	if _, err := db.Exec(query); err != nil {
		return formatError(err, query)
	}
	query = `ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "toneDownstreamAPIKey" text NOT NULL DEFAULT ''`
	if _, err := db.Exec(query); err != nil {
		return formatError(err, query)
	}

	// Create indexes for performance
	query = `CREATE INDEX IF NOT EXISTS "idx_systems_preferred_apikey" ON "systems" ("preferredApiKeyId")`
	if _, err := db.Exec(query); err != nil {
		return formatError(err, query)
	}

	query = `CREATE INDEX IF NOT EXISTS "idx_talkgroups_preferred_apikey" ON "talkgroups" ("preferredApiKeyId")`
	if _, err := db.Exec(query); err != nil {
		return formatError(err, query)
	}

	log.Println("enhanced duplicate detection migration completed successfully")

	return nil
}

// migrateRemoveUserAlertPreferencesCascadeDelete removes CASCADE DELETE from userAlertPreferences and deviceTokens foreign keys
// This prevents user alert preferences and FCM tokens from being deleted when related records are updated
func migrateRemoveUserAlertPreferencesCascadeDelete(db *Database) error {
	log.Println("migrating user alert preferences and device tokens to remove CASCADE DELETE...")

	// Drop and recreate userAlertPreferences foreign key constraints WITHOUT CASCADE DELETE
	queries := []string{
		`ALTER TABLE "userAlertPreferences" DROP CONSTRAINT IF EXISTS "userAlertPreferences_userId_fkey"`,
		`ALTER TABLE "userAlertPreferences" ADD CONSTRAINT "userAlertPreferences_userId_fkey" FOREIGN KEY ("userId") REFERENCES "users"("userId")`,
	}

	for _, query := range queries {
		if _, err := db.Exec(query); err != nil {
			log.Printf("migration note (userAlertPreferences userId): %v", err)
		}
	}

	// Drop and recreate deviceTokens foreign key constraint WITHOUT CASCADE DELETE
	queries = []string{
		`ALTER TABLE "deviceTokens" DROP CONSTRAINT IF EXISTS "deviceTokens_userId_fkey"`,
		`ALTER TABLE "deviceTokens" ADD CONSTRAINT "deviceTokens_userId_fkey" FOREIGN KEY ("userId") REFERENCES "users"("userId")`,
	}

	for _, query := range queries {
		if _, err := db.Exec(query); err != nil {
			log.Printf("migration note (deviceTokens userId): %v", err)
		}
	}

	log.Println("user alert preferences and device tokens CASCADE DELETE constraints removed successfully")

	return nil
}

// migrateSystemHealthAlertOptions adds default values for system health alert settings
// These options were added in Beta 8/9 but never had a migration to initialize them
func migrateSystemHealthAlertOptions(db *Database) error {
	log.Println("migrating system health alert options...")

	// List of all system health alert options with their default values
	options := map[string]string{
		"systemHealthAlertsEnabled":         "true",
		"transcriptionFailureAlertsEnabled": "true",
		"toneDetectionAlertsEnabled":        "true",
		"noAudioAlertsEnabled":              "true",
		"transcriptionFailureThreshold":     "10",
		"transcriptionFailureTimeWindow":    "24",
		"toneDetectionIssueThreshold":       "5",
		"toneDetectionTimeWindow":           "24",
		"noAudioThresholdMinutes":           "30",
		"noAudioMultiplier":                 "1.5",
		"noAudioTimeWindow":                 "24",
		"noAudioHistoricalDataDays":         "7",
		"transcriptionFailureRepeatMinutes": "60",
		"toneDetectionRepeatMinutes":        "60",
		"noAudioRepeatMinutes":              "30",
		"alertRetentionDays":                "5",
	}

	// Insert each option if it doesn't already exist
	for key, value := range options {
		query := fmt.Sprintf(`INSERT INTO "options" ("key", "value") 
		         SELECT '%s', '%s'
		         WHERE NOT EXISTS (SELECT 1 FROM "options" WHERE "key" = '%s')`,
			escapeQuotes(key), value, escapeQuotes(key))

		if _, err := db.Exec(query); err != nil {
			// Log but don't fail migration if individual option fails
			log.Printf("migration note for option %s: %v", key, err)
		}
	}

	log.Println("system health alert options migration completed successfully")

	return nil
}

// migrateCallUnitsLabel adds a "label" column to the callUnits table to persist
// P25 talker aliases and other dynamic unit labels submitted with calls.
func migrateCallUnitsLabel(db *Database) error {
	var exists bool
	if err := db.Sql.QueryRow(`
		SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_schema = 'public'
			  AND table_name = 'callUnits'
			  AND column_name = 'label'
		)`).Scan(&exists); err != nil {
		return fmt.Errorf("check label column: %w", err)
	}
	if exists {
		return nil
	}

	log.Println("migrating callUnits: adding label column for P25 talker aliases...")
	// Avoid ADD COLUMN ... NOT NULL DEFAULT in one step — on some Postgres builds that
	// rewrites large callUnits tables and can drop the client connection (unexpected EOF).
	if _, err := db.Exec(`ALTER TABLE "callUnits" ADD COLUMN IF NOT EXISTS "label" text`); err != nil {
		return fmt.Errorf("add label column: %w", err)
	}
	if _, err := db.Exec(`ALTER TABLE "callUnits" ALTER COLUMN "label" SET DEFAULT ''`); err != nil {
		log.Printf("migration note (callUnits label default): %v", err)
	}
	if _, err := db.Exec(`UPDATE "callUnits" SET "label" = '' WHERE "label" IS NULL`); err != nil {
		log.Printf("migration note (callUnits label null fill): %v", err)
	} else if _, err := db.Exec(`ALTER TABLE "callUnits" ALTER COLUMN "label" SET NOT NULL`); err != nil {
		log.Printf("migration note (callUnits label not null): %v", err)
	}
	_, _ = db.Exec(`INSERT INTO "rdioScannerMeta" ("name") VALUES ('20260303000000-callunits-label') ON CONFLICT ("name") DO NOTHING`)
	log.Println("callUnits label column migration completed")
	return nil
}

// migrateAudioConversionModes clamps any audioConversion values of 4 or 5
// (the old Aggressive/Maximum LUFS modes that no longer exist) down to 3
// (loud normalization), which is the closest equivalent.
func migrateAudioConversionModes(db *Database) error {
	query := `UPDATE "options" SET "value" = '3' WHERE "key" = 'audioConversion' AND "value" IN ('4', '5')`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note (audioConversionModes): %v", err)
	}
	return nil
}

// migrateRemoveAudioCodecBitrate removes the audioCodec and audioBitrate rows from
// the options table. These settings were removed in favour of a fixed AAC/32k pipeline
// that matches rdio-scanner's original behaviour.
func migrateRemoveAudioCodecBitrate(db *Database) error {
	for _, key := range []string{"audioCodec", "audioBitrate"} {
		query := fmt.Sprintf(`DELETE FROM "options" WHERE "key" = '%s'`, key)
		if _, err := db.Exec(query); err != nil {
			log.Printf("migration note (removeAudioCodecBitrate %s): %v", key, err)
		}
	}
	return nil
}

// migrateLinkedVoiceTalkgroup adds the three cross-talkgroup voice association columns to the
// talkgroups table.  All default to 0, which disables the feature — existing behaviour is
// completely unchanged for talkgroups that are not explicitly configured.
func migrateLinkedVoiceTalkgroup(db *Database) error {
	queries := []string{
		`ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "linkedVoiceTalkgroupRef" integer NOT NULL DEFAULT 0`,
		`ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "linkedVoiceWindowSeconds" integer NOT NULL DEFAULT 0`,
		`ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "linkedVoiceMinDurationSeconds" integer NOT NULL DEFAULT 0`,
	}
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			log.Printf("migration note (linkedVoiceTalkgroup): %v", err)
		}
	}
	return nil
}

// migrateAlertCooldown adds the alertCooldownSeconds column to the talkgroups table.
// This enables per-talkgroup suppression of repeat alert notifications (e.g. for
// departments that always double-page).  DEFAULT 0 means disabled — existing
// behaviour is completely unchanged for all talkgroups that are not explicitly configured.
func migrateAlertCooldown(db *Database) error {
	query := `ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "alertCooldownSeconds" integer NOT NULL DEFAULT 0`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note (alertCooldownSeconds): %v", err)
	}
	return nil
}

// migrateLogsIndex adds a timestamp index to the logs table for fast searching.
// Without this index, COUNT(*) / ORDER BY queries do full table scans that time
// out when there are millions of log rows.
func migrateLogsIndex(db *Database) error {
	log.Println("migrating logs timestamp index...")

	// Check whether the index already exists to make this idempotent.
	// We can't use IF NOT EXISTS with CONCURRENTLY, so we check manually.
	var exists bool
	checkQuery := `SELECT EXISTS (
		SELECT 1 FROM pg_indexes
		WHERE tablename = 'logs' AND indexname = 'logs_timestamp_idx'
	)`
	if err := db.Sql.QueryRow(checkQuery).Scan(&exists); err != nil {
		// Non-fatal: fall back to a regular CREATE INDEX IF NOT EXISTS
		log.Printf("migration note (logs index check): %v", err)
		if _, err2 := db.Exec(`CREATE INDEX IF NOT EXISTS "logs_timestamp_idx" ON "logs" ("timestamp" DESC)`); err2 != nil {
			return fmt.Errorf("migrateLogsIndex: %w", err2)
		}
		log.Println("logs timestamp index migration completed successfully")
		return nil
	}

	if exists {
		log.Println("logs timestamp index already exists, skipping")
		return nil
	}

	log.Println("logs timestamp index will be built in background after startup")
	return nil
}

func ensureLogsTimestampIndexBackground(db *Database) {
	var exists bool
	checkQuery := `SELECT EXISTS (
		SELECT 1 FROM pg_indexes
		WHERE tablename = 'logs' AND indexname = 'logs_timestamp_idx'
	)`
	if err := db.Sql.QueryRow(checkQuery).Scan(&exists); err != nil {
		writeLogStdout(fmt.Sprintf("migration note (logs timestamp index check): %v", err))
		return
	}
	if exists {
		return
	}

	writeLogStdout("building logs_timestamp_idx concurrently in background...")
	if _, err := db.Exec(`CREATE INDEX CONCURRENTLY "logs_timestamp_idx" ON "logs" ("timestamp" DESC)`); err != nil {
		writeLogStdout(fmt.Sprintf("migration note (logs timestamp index): %v", err))
		return
	}
	writeLogStdout("logs timestamp index build completed")
}

// deferPostStartupMaintenance runs heavy, non-critical DB work after the server
// is listening and call workers are running.
func deferPostStartupMaintenance(db *Database) {
	go ensureBootstrapIndexesBackground(db)
	go ensureLogsTimestampIndexBackground(db)
	startLogsCategoryMaintenance(db)
}

// migrateAudioFingerprinting adds the audioFingerprint column to the calls table.
// The column stores a comma-separated list of int32 values representing the
// spectral fingerprint used for content-based duplicate detection.
func migrateAudioFingerprinting(db *Database) error {
	log.Println("migrating audio fingerprint column...")

	query := `ALTER TABLE "calls" ADD COLUMN IF NOT EXISTS "audioFingerprint" text NOT NULL DEFAULT ''`
	if _, err := db.Exec(query); err != nil {
		return fmt.Errorf("migrateAudioFingerprinting: %w", err)
	}

	log.Println("audio fingerprint migration completed successfully")
	return nil
}

// migrateRegistrationCodesLabel adds the optional label column to registrationCodes
// so admins can give each code a human-readable name for easy tracking.
func migrateRegistrationCodesLabel(db *Database) error {
	query := `ALTER TABLE "registrationCodes" ADD COLUMN IF NOT EXISTS "label" text NOT NULL DEFAULT ''`
	if _, err := db.Exec(query); err != nil {
		return fmt.Errorf("migrateRegistrationCodesLabel: %w", err)
	}
	return nil
}

// migrateChannelNotificationSounds adds per-channel and per-tone-set notification sound
// columns to userAlertPreferences. Empty string means "use device global default".
func migrateChannelNotificationSounds(db *Database) error {
	queries := []string{
		`ALTER TABLE "userAlertPreferences" ADD COLUMN IF NOT EXISTS "notificationSound" text NOT NULL DEFAULT ''`,
		`ALTER TABLE "userAlertPreferences" ADD COLUMN IF NOT EXISTS "toneSetSounds"     text NOT NULL DEFAULT '{}'`,
	}
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			return fmt.Errorf("migrateChannelNotificationSounds: %w", err)
		}
	}
	return nil
}

// migrateAlertsEnabled adds the alertsEnabled column to both systems and talkgroups.
// Default true preserves existing behaviour — all systems/talkgroups continue to allow
// alerts and transcription unless an admin explicitly disables them.
func migrateAlertsEnabled(db *Database) error {
	queries := []string{
		`ALTER TABLE "systems"    ADD COLUMN IF NOT EXISTS "alertsEnabled" boolean NOT NULL DEFAULT true`,
		`ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "alertsEnabled" boolean NOT NULL DEFAULT true`,
	}
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			return fmt.Errorf("migrateAlertsEnabled: %w", err)
		}
	}
	return nil
}

// migrateTranscriptionPrompt adds a per-system and per-talkgroup transcriptionPrompt column.
// When non-empty, it overrides the global transcription prompt configured in options.
// DEFAULT ” means all existing rows use the global prompt — no change to existing behaviour.
func migrateTranscriptionPrompt(db *Database) error {
	queries := []string{
		`ALTER TABLE "systems"    ADD COLUMN IF NOT EXISTS "transcriptionPrompt" text NOT NULL DEFAULT ''`,
		`ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "transcriptionPrompt" text NOT NULL DEFAULT ''`,
	}
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			return fmt.Errorf("migrateTranscriptionPrompt: %w", err)
		}
	}
	return nil
}

// migrateAutoPopulateAlertsEnabled adds per-system control for alertsEnabled on auto-populated talkgroups.
// Default true matches prior expectation that new autopop TGs participate in alerts when the system allows it.
func migrateAutoPopulateAlertsEnabled(db *Database) error {
	q := `ALTER TABLE "systems" ADD COLUMN IF NOT EXISTS "autoPopulateAlertsEnabled" boolean NOT NULL DEFAULT true`
	if _, err := db.Exec(q); err != nil {
		return fmt.Errorf("migrateAutoPopulateAlertsEnabled: %w", err)
	}
	return nil
}

// migrateAutoPopulateUnits adds per-system control for merging heard unit refs/labels into the unit list.
// Default false: unit list is not modified unless the admin enables it.
func migrateAutoPopulateUnits(db *Database) error {
	q := `ALTER TABLE "systems" ADD COLUMN IF NOT EXISTS "autoPopulateUnits" boolean NOT NULL DEFAULT false`
	if _, err := db.Exec(q); err != nil {
		return fmt.Errorf("migrateAutoPopulateUnits: %w", err)
	}
	return nil
}

// migratePagerAlert adds the pagerAlert column to userAlertPreferences so the
// pager-style alert playback toggle is persisted server-side.
func migratePagerAlert(db *Database) error {
	q := `ALTER TABLE "userAlertPreferences" ADD COLUMN IF NOT EXISTS "pagerAlert" boolean NOT NULL DEFAULT false`
	if _, err := db.Exec(q); err != nil {
		return fmt.Errorf("migratePagerAlert: %w", err)
	}
	return nil
}

// migrateToneSetPagerAlerts adds the toneSetPagerAlerts JSON column to
// userAlertPreferences so per-tone-set pager-alert toggles are persisted.
func migrateToneSetPagerAlerts(db *Database) error {
	q := `ALTER TABLE "userAlertPreferences" ADD COLUMN IF NOT EXISTS "toneSetPagerAlerts" text NOT NULL DEFAULT '{}'`
	if _, err := db.Exec(q); err != nil {
		return fmt.Errorf("migrateToneSetPagerAlerts: %w", err)
	}
	return nil
}

// migrateCallsDuplicateAudioOf adds two columns that support cross-talkgroup
// duplicate audio suppression. When the same P25 transmission is broadcast on
// multiple talkgroups simultaneously (a patch), the second call stored gets
// duplicateAudioOf set to the first call's callId. duplicateAudioOfTgRef holds
// the original call's talkgroupRef so per-client filtering at emit time needs
// no extra DB join. Both default to 0 (not a duplicate).
func migrateCallsDuplicateAudioOf(db *Database) error {
	queries := []string{
		`ALTER TABLE "calls" ADD COLUMN IF NOT EXISTS "duplicateAudioOf" bigint NOT NULL DEFAULT 0`,
		`ALTER TABLE "calls" ADD COLUMN IF NOT EXISTS "duplicateAudioOfTgRef" integer NOT NULL DEFAULT 0`,
	}
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			return fmt.Errorf("migrateCallsDuplicateAudioOf: %w", err)
		}
	}
	return nil
}

// migrateCallsAudioDuration adds a persisted audio duration column to the calls
// table. Duration is computed once at ingestion via ffprobe and stored so that
// duplicate-detection queries can filter candidates by duration ratio without
// re-running ffprobe on every candidate audio blob.
func migrateCallsAudioDuration(db *Database) error {
	q := `ALTER TABLE "calls" ADD COLUMN IF NOT EXISTS "audioDuration" real NOT NULL DEFAULT 0`
	if _, err := db.Exec(q); err != nil {
		return fmt.Errorf("migrateCallsAudioDuration: %w", err)
	}
	return nil
}

func migrateCallsIsDuplicate(db *Database) error {
	q := `ALTER TABLE "calls" ADD COLUMN IF NOT EXISTS "isDuplicate" boolean NOT NULL DEFAULT false`
	if _, err := db.Exec(q); err != nil {
		return fmt.Errorf("migrateCallsIsDuplicate: %w", err)
	}
	return nil
}

// migrateCallsVerifiedDuplicate adds a nullable boolean for human review.
// NULL = unreviewed, TRUE = confirmed duplicate, FALSE = confirmed not a duplicate.
func migrateCallsVerifiedDuplicate(db *Database) error {
	q := `ALTER TABLE "calls" ADD COLUMN IF NOT EXISTS "verifiedDuplicate" boolean`
	if _, err := db.Exec(q); err != nil {
		return fmt.Errorf("migrateCallsVerifiedDuplicate: %w", err)
	}
	return nil
}

// migratePostgresSiteRefToText converts the sites.siteRef column from INTEGER
// to TEXT on PostgreSQL installations. The earlier migrateEnhancedDuplicateDetection
// migration performed this conversion for SQLite using pragma_table_info, which is
// a no-op on PostgreSQL. As a result, siteRef remained INTEGER on PostgreSQL, causing
// INSERT/SELECT type-mismatch errors when the application code treats it as a string.
// This migration uses PostgreSQL's information_schema to detect the column type and
// ALTERs it in-place, then drops the orphaned siteRef_new TEXT column if present.
func migratePostgresSiteRefToText(db *Database) error {
	// Determine the current data type of the siteRef column.
	var dataType string
	checkQuery := `SELECT data_type FROM information_schema.columns WHERE table_name = 'sites' AND column_name = 'siteRef'`
	err := db.Sql.QueryRow(checkQuery).Scan(&dataType)
	if err != nil {
		// Column may not exist yet — skip silently.
		return nil
	}

	if dataType != "text" && dataType != "character varying" {
		log.Println("migrating sites.siteRef column type from integer to text...")
		alterQuery := `ALTER TABLE "sites" ALTER COLUMN "siteRef" TYPE TEXT USING "siteRef"::TEXT`
		if _, err := db.Exec(alterQuery); err != nil {
			return fmt.Errorf("migratePostgresSiteRefToText: %w", err)
		}
	}

	// Drop the orphaned siteRef_new TEXT column left by the earlier SQLite migration
	// attempt, if it still exists on this database.
	var orphanCount int
	orphanCheck := `SELECT COUNT(*) FROM information_schema.columns WHERE table_name = 'sites' AND column_name = 'siteRef_new'`
	if err := db.Sql.QueryRow(orphanCheck).Scan(&orphanCount); err == nil && orphanCount > 0 {
		if _, err := db.Exec(`ALTER TABLE "sites" DROP COLUMN IF EXISTS "siteRef_new"`); err != nil {
			log.Printf("migratePostgresSiteRefToText: could not drop orphaned siteRef_new column: %v", err)
		}
	}

	return nil
}

// migrateCallsAudioHash adds a SHA-256 PCM content hash column to the calls
// table and an index for fast lookup. The hash is computed by decoding the
// audio to raw PCM and hashing the samples, making it codec/container-agnostic.
// Empty string for rows ingested before this migration was added.
func migrateCallsAudioHash(db *Database) error {
	if _, err := db.Exec(`ALTER TABLE "calls" ADD COLUMN IF NOT EXISTS "audioHash" text NOT NULL DEFAULT ''`); err != nil {
		return fmt.Errorf("migrateCallsAudioHash: %w", err)
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS "idx_calls_audioHash" ON "calls" ("systemId", "talkgroupId", "audioHash") WHERE "audioHash" != ''`); err != nil {
		log.Printf("migration note (calls audioHash index): %v", err)
	}
	return nil
}

func migrateCallsTrainingReview(db *Database) error {
	for _, q := range []string{
		`ALTER TABLE "calls" ADD COLUMN IF NOT EXISTS "reviewedTranscript" text NOT NULL DEFAULT ''`,
		`ALTER TABLE "calls" ADD COLUMN IF NOT EXISTS "trainingReviewStatus" text NOT NULL DEFAULT ''`,
	} {
		if _, err := db.Exec(q); err != nil {
			return fmt.Errorf("migrateCallsTrainingReview: %w", err)
		}
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS "calls_training_review_idx" ON "calls" ("trainingReviewStatus", "transcriptionStatus", "timestamp" DESC)`); err != nil {
		log.Printf("migration note (calls training review index): %v", err)
	}
	// Partial index for the pending-review queue (callId DESC matches list query).
	partial := `CREATE INDEX IF NOT EXISTS "calls_transcript_review_pending_idx" ON "calls" ("callId" DESC) WHERE "transcript" <> '' AND "transcriptionStatus" = 'completed' AND COALESCE("trainingReviewStatus", '') <> 'submitted'`
	if _, err := db.Exec(partial); err != nil {
		// SQLite < 3.8 or older PG without partial indexes — non-fatal.
		log.Printf("migrateCallsTrainingReview: partial index skipped: %v", err)
	}
	return nil
}

// migrateToneSetAutoLearn adds auto-learn tone set support.
func migrateToneSetAutoLearn(db *Database) error {
	queries := []string{
		`CREATE TABLE IF NOT EXISTS "toneSetLearnCandidates" (
			"candidateId" bigserial NOT NULL PRIMARY KEY,
			"systemId" bigint NOT NULL,
			"talkgroupId" bigint NOT NULL,
			"signatureHash" text NOT NULL,
			"patternType" text NOT NULL,
			"toneSetDraft" text NOT NULL DEFAULT '{}',
			"callRecords" text NOT NULL DEFAULT '[]',
			"firstSeenAt" bigint NOT NULL DEFAULT 0,
			"lastSeenAt" bigint NOT NULL DEFAULT 0,
			"reviewEmailedAt" bigint NOT NULL DEFAULT 0
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS "toneSetLearnCandidates_sig_idx" ON "toneSetLearnCandidates" ("systemId", "talkgroupId", "signatureHash")`,
		`ALTER TABLE "systems" ADD COLUMN IF NOT EXISTS "autoLearnToneSets" boolean NOT NULL DEFAULT false`,
		`ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "autoLearnToneSets" boolean NOT NULL DEFAULT false`,
		`ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "alertingTalkgroup" boolean NOT NULL DEFAULT false`,
	}
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			log.Printf("migrateToneSetAutoLearn note: %v", err)
		}
	}
	return nil
}

func migrateBulkToneDetection(db *Database) error {
	queries := []string{
		`ALTER TABLE "systems" ADD COLUMN IF NOT EXISTS "bulkToneDetectionEnabled" boolean NOT NULL DEFAULT false`,
		`ALTER TABLE "systems" ADD COLUMN IF NOT EXISTS "bulkToneDetectionTagIds" text NOT NULL DEFAULT '[]'`,
		`ALTER TABLE "systems" ADD COLUMN IF NOT EXISTS "bulkToneDetectionAutoOffDays" integer NOT NULL DEFAULT 0`,
		`ALTER TABLE "systems" ADD COLUMN IF NOT EXISTS "bulkToneDetectionExpiresAt" bigint NOT NULL DEFAULT 0`,
	}
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			log.Printf("migrateBulkToneDetection note: %v", err)
		}
	}
	return nil
}

// migrateUnitAliasAutoLearn adds auto-learn unit alias support.
func migrateUnitAliasAutoLearn(db *Database) error {
	queries := []string{
		`CREATE TABLE IF NOT EXISTS "unitAliasLearnCandidates" (
			"candidateId" bigserial NOT NULL PRIMARY KEY,
			"systemId" bigint NOT NULL,
			"talkgroupId" bigint NOT NULL,
			"unitRef" bigint NOT NULL,
			"callRecords" text NOT NULL DEFAULT '[]',
			"firstSeenAt" bigint NOT NULL DEFAULT 0,
			"lastSeenAt" bigint NOT NULL DEFAULT 0,
			"finalizedAt" bigint NOT NULL DEFAULT 0
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS "unitAliasLearnCandidates_ref_idx" ON "unitAliasLearnCandidates" ("systemId", "talkgroupId", "unitRef")`,
		`ALTER TABLE "systems" ADD COLUMN IF NOT EXISTS "autoLearnUnitAliases" boolean NOT NULL DEFAULT false`,
		`ALTER TABLE "systems" ADD COLUMN IF NOT EXISTS "autoLearnUnitAliasesAutoOffDays" integer NOT NULL DEFAULT 0`,
		`ALTER TABLE "systems" ADD COLUMN IF NOT EXISTS "autoLearnUnitAliasesExpiresAt" bigint NOT NULL DEFAULT 0`,
		`ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "autoLearnUnitAliases" boolean NOT NULL DEFAULT false`,
	}
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			log.Printf("migrateUnitAliasAutoLearn note: %v", err)
		}
	}
	return nil
}

// migrateUnitAliasSuggestionsReview adds Accept/Dismiss review columns for unit alias learning.
func migrateUnitAliasSuggestionsReview(db *Database) error {
	queries := []string{
		`ALTER TABLE "unitAliasLearnCandidates" ADD COLUMN IF NOT EXISTS "suggestedLabel" text NOT NULL DEFAULT ''`,
		`ALTER TABLE "unitAliasLearnCandidates" ADD COLUMN IF NOT EXISTS "reason" text NOT NULL DEFAULT ''`,
		`ALTER TABLE "unitAliasLearnCandidates" ADD COLUMN IF NOT EXISTS "usedOpenAI" boolean NOT NULL DEFAULT false`,
		`ALTER TABLE "unitAliasLearnCandidates" ADD COLUMN IF NOT EXISTS "acceptedAt" bigint NOT NULL DEFAULT 0`,
		`ALTER TABLE "unitAliasLearnCandidates" ADD COLUMN IF NOT EXISTS "dismissedAt" bigint NOT NULL DEFAULT 0`,
		`CREATE INDEX IF NOT EXISTS "unitAliasLearnCandidates_review_idx" ON "unitAliasLearnCandidates" ("systemId", "dismissedAt", "acceptedAt", "finalizedAt", "lastSeenAt" DESC)`,
	}
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			log.Printf("migrateUnitAliasSuggestionsReview note: %v", err)
		}
	}
	return nil
}

// migrateAutoLearnTagRollout adds tag-based rollout for tone and unit alias auto-learn.
func migrateAutoLearnTagRollout(db *Database) error {
	queries := []string{
		`ALTER TABLE "systems" ADD COLUMN IF NOT EXISTS "autoLearnToneSetsTagIds" text NOT NULL DEFAULT '[]'`,
		`ALTER TABLE "systems" ADD COLUMN IF NOT EXISTS "autoLearnToneSetsAutoOffDays" integer NOT NULL DEFAULT 0`,
		`ALTER TABLE "systems" ADD COLUMN IF NOT EXISTS "autoLearnToneSetsExpiresAt" bigint NOT NULL DEFAULT 0`,
		`ALTER TABLE "systems" ADD COLUMN IF NOT EXISTS "autoLearnUnitAliasesTagIds" text NOT NULL DEFAULT '[]'`,
	}
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			log.Printf("migrateAutoLearnTagRollout note: %v", err)
		}
	}
	return nil
}

const (
	logsCategoryMigrationID      = "20260608000000-logs-category"
	logsAPIRecategorizeMigration = "20260608000001-logs-api-recategorize"
)

func logsMigrationDone(db *Database, name string) bool {
	var count int
	if err := db.Sql.QueryRow(`SELECT COUNT(*) FROM "rdioScannerMeta" WHERE "name" = $1`, name).Scan(&count); err != nil {
		return false
	}
	return count > 0
}

func markLogsMigrationDone(db *Database, name string) {
	if _, err := db.Exec(`INSERT INTO "rdioScannerMeta" ("name") VALUES ($1) ON CONFLICT ("name") DO NOTHING`, name); err != nil {
		log.Printf("migration note (%s): %v", name, err)
	}
}

func batchUpdateLogCategories(db *Database, logIDs []int64, categories []string) error {
	if len(logIDs) == 0 {
		return nil
	}
	_, err := db.Exec(`
		UPDATE "logs" AS l
		SET "category" = v.category
		FROM (
			SELECT unnest($1::bigint[]) AS "logId",
			       unnest($2::text[]) AS category
		) AS v
		WHERE l."logId" = v."logId"
	`, pq.Array(logIDs), pq.Array(categories))
	return err
}

// migrateLogsCategory adds the category column during schema migration only.
// Index build and row backfill are deferred to startLogsCategoryMaintenance so
// startup, call ingest, and client serving are not blocked on large log tables.
//
// Important: do NOT use ADD COLUMN ... NOT NULL DEFAULT in one step. On PostgreSQL
// versions that rewrite the table for that form, existing btree indexes are
// rebuilt. Some installs have oversized log "message" values (and occasionally
// an index that includes message), which then fails with SQLSTATE 54000
// ("index row requires N bytes, maximum size is 8191") and blocks startup.
func migrateLogsCategory(db *Database) error {
	log.Println("migrating logs category column...")

	var exists bool
	check := `
		SELECT EXISTS (
			SELECT 1
			FROM information_schema.columns
			WHERE table_schema = 'public'
			  AND table_name = 'logs'
			  AND column_name = 'category'
		)`
	if err := db.Sql.QueryRow(check).Scan(&exists); err != nil {
		// Non-fatal: admin log filtering works without categories.
		log.Printf("migration note (logs category column check): %v", err)
		return nil
	}
	if exists {
		log.Println("logs category column already exists, skipping")
		return nil
	}

	// Nullable, no DEFAULT — metadata-only on all supported PG versions (no rewrite).
	if _, err := db.Exec(`ALTER TABLE "logs" ADD COLUMN "category" text`); err != nil {
		log.Printf("migration note (logs category add column): %v", err)
		return nil
	}
	if _, err := db.Exec(`ALTER TABLE "logs" ALTER COLUMN "category" SET DEFAULT 'system'`); err != nil {
		log.Printf("migration note (logs category default): %v", err)
	}

	log.Println("logs category column added (backfill/index deferred to background)")
	return nil
}

// startLogsCategoryMaintenance runs after the server is ready. It builds the
// category index and backfills rows in small throttled batches so the shared
// DB pool stays available for calls and live clients.
func startLogsCategoryMaintenance(db *Database) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				writeLogStdout(fmt.Sprintf("logs category maintenance panic: %v", r))
			}
		}()

		if !logsMigrationDone(db, logsCategoryMigrationID) {
			writeLogStdout("logs category backfill started in background")
			createLogsCategoryIndexBackground(db)
			backfillLogsCategory(db)
		}

		if !logsMigrationDone(db, logsAPIRecategorizeMigration) {
			writeLogStdout("logs api recategorize started in background")
			backfillLogsAPIRecategorize(db)
		}
	}()
}

func createLogsCategoryIndexBackground(db *Database) {
	dropInvalidLogsIndexes(db)

	var exists bool
	checkQuery := `SELECT EXISTS (
		SELECT 1 FROM pg_indexes
		WHERE tablename = 'logs' AND indexname = 'logs_category_timestamp_idx'
	)`
	if err := db.Sql.QueryRow(checkQuery).Scan(&exists); err != nil {
		log.Printf("migration note (logs category index check): %v", err)
		if _, err2 := db.Exec(`CREATE INDEX IF NOT EXISTS "logs_category_timestamp_idx" ON "logs" ("category", "timestamp" DESC)`); err2 != nil {
			log.Printf("migration note (logs category index): %v", err2)
		}
		return
	}

	if exists {
		return
	}

	writeLogStdout("building logs_category_timestamp_idx concurrently in background...")
	if _, err := db.Exec(`CREATE INDEX CONCURRENTLY "logs_category_timestamp_idx" ON "logs" ("category", "timestamp" DESC)`); err != nil {
		writeLogStdout(fmt.Sprintf("migration note (logs category index): %v", err))
	}
}

// dropInvalidLogsIndexes removes leftover INVALID indexes from failed
// CREATE INDEX CONCURRENTLY attempts so later maintenance can retry cleanly.
func dropInvalidLogsIndexes(db *Database) {
	rows, err := db.Sql.Query(`
		SELECT c.relname
		FROM pg_class c
		JOIN pg_index i ON i.indexrelid = c.oid
		JOIN pg_class t ON t.oid = i.indrelid
		WHERE t.relname = 'logs'
		  AND NOT i.indisvalid
	`)
	if err != nil {
		writeLogStdout(fmt.Sprintf("migration note (logs invalid index scan): %v", err))
		return
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil || name == "" {
			continue
		}
		names = append(names, name)
	}
	for _, name := range names {
		writeLogStdout(fmt.Sprintf("dropping invalid logs index %s...", name))
		q := fmt.Sprintf(`DROP INDEX CONCURRENTLY IF EXISTS %s`, pq.QuoteIdentifier(name))
		if _, err := db.Exec(q); err != nil {
			writeLogStdout(fmt.Sprintf("migration note (drop invalid logs index %s): %v", name, err))
		}
	}
}

func backfillLogsAPIRecategorize(db *Database) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("logs api recategorize panic: %v", r)
		}
	}()

	const batchSize = 200
	const batchPause = 500 * time.Millisecond
	var lastID int64
	updated := 0

	for {
		rows, err := db.Sql.Query(`
			SELECT "logId", "message"
			FROM "logs"
			WHERE "logId" > $1
			  AND "message" ILIKE 'api:%'
			  AND "category" = 'calls'
			ORDER BY "logId"
			LIMIT $2
		`, lastID, batchSize)
		if err != nil {
			writeLogStdout(fmt.Sprintf("logs api recategorize query failed: %v", err))
			return
		}

		logIDs := make([]int64, 0, batchSize)
		categories := make([]string, 0, batchSize)
		batchCount := 0
		for rows.Next() {
			var logID int64
			var msg string
			if err := rows.Scan(&logID, &msg); err != nil {
				continue
			}
			lastID = logID
			batchCount++
			category := CategorizeLogMessage(msg)
			if category == LogCategoryCalls {
				continue
			}
			logIDs = append(logIDs, logID)
			categories = append(categories, category)
		}
		rows.Close()

		if len(logIDs) > 0 {
			if err := batchUpdateLogCategories(db, logIDs, categories); err != nil {
				writeLogStdout(fmt.Sprintf("logs api recategorize batch update failed: %v", err))
				return
			}
			updated += len(logIDs)
		}

		if batchCount < batchSize {
			break
		}
		time.Sleep(batchPause)
	}

	markLogsMigrationDone(db, logsAPIRecategorizeMigration)

	if updated > 0 {
		writeLogStdout(fmt.Sprintf("logs api recategorize completed (%d rows updated)", updated))
	} else {
		writeLogStdout("logs api recategorize completed (no rows needed updating)")
	}
}

func backfillLogsCategory(db *Database) {
	const batchSize = 200
	const batchPause = 500 * time.Millisecond
	var lastID int64
	updated := 0

	for {
		rows, err := db.Sql.Query(`
			SELECT "logId", "message"
			FROM "logs"
			WHERE "logId" > $1
			  AND ("category" IS NULL OR "category" = 'system')
			ORDER BY "logId"
			LIMIT $2
		`, lastID, batchSize)
		if err != nil {
			writeLogStdout(fmt.Sprintf("logs category backfill query failed: %v", err))
			return
		}

		logIDs := make([]int64, 0, batchSize)
		categories := make([]string, 0, batchSize)
		batchCount := 0
		for rows.Next() {
			var logID int64
			var msg string
			if err := rows.Scan(&logID, &msg); err != nil {
				continue
			}
			lastID = logID
			batchCount++
			logIDs = append(logIDs, logID)
			categories = append(categories, CategorizeLogMessage(msg))
		}
		rows.Close()

		if len(logIDs) > 0 {
			if err := batchUpdateLogCategories(db, logIDs, categories); err != nil {
				writeLogStdout(fmt.Sprintf("logs category backfill batch update failed: %v", err))
				return
			}
			updated += len(logIDs)
		}

		if batchCount < batchSize {
			break
		}
		if updated%10000 == 0 {
			writeLogStdout(fmt.Sprintf("logs category backfill: %d rows updated...", updated))
		}
		time.Sleep(batchPause)
	}

	// Fill any remaining NULLs, then tighten the column once data is safe.
	if _, err := db.Exec(`UPDATE "logs" SET "category" = 'system' WHERE "category" IS NULL`); err != nil {
		writeLogStdout(fmt.Sprintf("logs category null fill failed: %v", err))
	} else if _, err := db.Exec(`ALTER TABLE "logs" ALTER COLUMN "category" SET NOT NULL`); err != nil {
		writeLogStdout(fmt.Sprintf("migration note (logs category set not null): %v", err))
	}

	markLogsMigrationDone(db, logsCategoryMigrationID)
	writeLogStdout(fmt.Sprintf("logs category backfill completed (%d rows categorized)", updated))
}

// migrateSdrtrunkHealth stores the latest one-way health report from each SDRTrunk API key.
func migrateSdrtrunkHealth(db *Database) error {
	query := `CREATE TABLE IF NOT EXISTS "sdrtrunkHealth" (
		"apikeyId" bigint PRIMARY KEY,
		"systemRef" integer NOT NULL DEFAULT 0,
		"receivedAt" bigint NOT NULL DEFAULT 0,
		"reporting" boolean NOT NULL DEFAULT true,
		"version" text NOT NULL DEFAULT '',
		"uploaderState" text NOT NULL DEFAULT '',
		"controlLost" boolean NOT NULL DEFAULT false,
		"tunerError" boolean NOT NULL DEFAULT false,
		"uploaderError" boolean NOT NULL DEFAULT false,
		"report" text NOT NULL DEFAULT ''
	)`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note (sdrtrunk health): %v", err)
	}
	return nil
}

// migrateSystemHealthAlertMute lets a system admin opt out of server health pushes.
func migrateSystemHealthAlertMute(db *Database) error {
	if _, err := db.Exec(`ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "muteSystemHealthAlerts" boolean NOT NULL DEFAULT false`); err != nil {
		return fmt.Errorf("system health alert mute: %v", err)
	}
	return nil
}

// migrateSdrtrunkNotControlChannels stores the channels an admin marked as
// conventional so their reported control channel loss is ignored.
func migrateSdrtrunkNotControlChannels(db *Database) error {
	if _, err := db.Exec(`ALTER TABLE "sdrtrunkHealth" ADD COLUMN IF NOT EXISTS "notControlChannels" text NOT NULL DEFAULT '[]'`); err != nil {
		return fmt.Errorf("sdrtrunk not-control channels: %v", err)
	}
	return nil
}

// migrateSdrtrunkAlertMute adds the per-site alert mute. A site that closed SDRTrunk
// now raises an offline alert too, so sites already quiet for over a day start
// with alerts off instead of all alerting on upgrade.
func migrateSdrtrunkAlertMute(db *Database) error {
	if _, err := db.Exec(`ALTER TABLE "sdrtrunkHealth" ADD COLUMN IF NOT EXISTS "alertsMutedUntil" bigint NOT NULL DEFAULT 0`); err != nil {
		return fmt.Errorf("sdrtrunk alert mute: %v", err)
	}
	const quietSitesOff = "sdrtrunkQuietSitesAlertsOff"
	if logsMigrationDone(db, quietSitesOff) {
		return nil
	}
	dayAgo := time.Now().Add(-24 * time.Hour).UnixMilli()
	if _, err := db.Exec(`UPDATE "sdrtrunkHealth" SET "alertsMutedUntil" = $1 WHERE "receivedAt" < $2 AND "report" NOT LIKE '%"role":"upload"%'`,
		sdrtrunkAlertsOff, dayAgo); err != nil {
		log.Printf("migration note (sdrtrunk alert mute for quiet sites): %v", err)
		return nil
	}
	markLogsMigrationDone(db, quietSitesOff)
	return nil
}

// migrateApikeyPurpose separates call-upload keys from SDRTrunk site control keys.
func migrateApikeyPurpose(db *Database) error {
	query := `ALTER TABLE "apikeys" ADD COLUMN IF NOT EXISTS "purpose" text NOT NULL DEFAULT 'upload'`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note (apikey purpose): %v", err)
	}
	return nil
}

// migrateApikeyNoAudioMonitoring adds per-API-key ingest liveness tracking and alert settings.
func migrateApikeyNoAudioMonitoring(db *Database) error {
	queries := []string{
		`ALTER TABLE "apikeys" ADD COLUMN IF NOT EXISTS "lastCallAt" bigint NOT NULL DEFAULT 0`,
		`ALTER TABLE "apikeys" ADD COLUMN IF NOT EXISTS "noAudioAlertsEnabled" boolean NOT NULL DEFAULT false`,
		`ALTER TABLE "apikeys" ADD COLUMN IF NOT EXISTS "noAudioThresholdMinutes" integer NOT NULL DEFAULT 10`,
	}
	for _, query := range queries {
		if _, err := db.Exec(query); err != nil {
			log.Printf("migration note (apikey no-audio): %v", err)
		}
	}
	return nil
}

// migrateRetentionDays adds per-system and per-talkgroup call retention overrides.
func migrateRetentionDays(db *Database) error {
	queries := []string{
		`ALTER TABLE "systems" ADD COLUMN IF NOT EXISTS "retentionDays" integer NOT NULL DEFAULT 0`,
		`ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "retentionDays" integer NOT NULL DEFAULT 0`,
	}
	for _, query := range queries {
		if _, err := db.Exec(query); err != nil {
			log.Printf("migration note (retention days): %v", err)
		}
	}
	return nil
}

// migrateSystemDuplicateDetection adds per-system duplicate detection toggle.
func migrateSystemDuplicateDetection(db *Database) error {
	query := `ALTER TABLE "systems" ADD COLUMN IF NOT EXISTS "duplicateDetectionEnabled" boolean NOT NULL DEFAULT true`
	if _, err := db.Exec(query); err != nil {
		log.Printf("migration note (system duplicate detection): %v", err)
	}
	return nil
}

// migrateKeywordAlertUnique removes duplicate keyword alert rows (same call) and
// adds a partial unique index so only one keyword alert can exist per call.
func migrateKeywordAlertUnique(db *Database) error {
	if db.Config.DbType != DbTypePostgresql {
		return nil
	}

	deleteDupes := `
		DELETE FROM "alerts" a
		USING "alerts" b
		WHERE a."alertType" = 'keyword'
		  AND b."alertType" = 'keyword'
		  AND a."callId" = b."callId"
		  AND a."systemId" = b."systemId"
		  AND a."talkgroupId" = b."talkgroupId"
		  AND a."alertId" > b."alertId"`
	if res, err := db.Exec(deleteDupes); err != nil {
		return fmt.Errorf("migrateKeywordAlertUnique dedupe: %w", err)
	} else if n, err := res.RowsAffected(); err == nil && n > 0 {
		log.Printf("migrateKeywordAlertUnique: removed %d duplicate keyword alert rows", n)
	}

	idx := `CREATE UNIQUE INDEX IF NOT EXISTS "alerts_keyword_call_uidx" ON "alerts" ("callId", "systemId", "talkgroupId") WHERE "alertType" = 'keyword'`
	if _, err := db.Exec(idx); err != nil {
		return fmt.Errorf("migrateKeywordAlertUnique index: %w", err)
	}
	return nil
}

// migrateAutoEnableNewTalkgroups adds a per-usergroup toggle controlling whether
// newly created systems/talkgroups are auto-granted (when access uses wildcards)
// and whether clients default those channels on in the livefeed map. Default false.
func migrateAutoEnableNewTalkgroups(db *Database) error {
	q := `ALTER TABLE "userGroups" ADD COLUMN IF NOT EXISTS "autoEnableNewTalkgroups" boolean NOT NULL DEFAULT false`
	if _, err := db.Exec(q); err != nil {
		return fmt.Errorf("migrateAutoEnableNewTalkgroups: %w", err)
	}
	return nil
}

// migrateTalkgroupHidden adds the "hidden" flag to talkgroups. A hidden talkgroup is
// removed from the channel list shown to users and no longer ingests new calls, but
// the talkgroup row (and therefore all calls, transcripts and alerts that reference it)
// is kept.
func migrateTalkgroupHidden(db *Database) error {
	if _, err := db.Exec(`ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "hidden" boolean NOT NULL DEFAULT false`); err != nil {
		return fmt.Errorf("migrateTalkgroupHidden: %w", err)
	}
	return nil
}

// migrateTalkgroupTranscriptionExclude opts a talkgroup out of STT when
// TranscribeAllCalls (or alert-driven transcription) would otherwise queue it.
func migrateTalkgroupTranscriptionExclude(db *Database) error {
	if _, err := db.Exec(`ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "transcriptionExclude" boolean NOT NULL DEFAULT false`); err != nil {
		return fmt.Errorf("migrateTalkgroupTranscriptionExclude: %w", err)
	}
	return nil
}

// migrateTalkgroupTranscribeOnToneOnly queues STT only when tone detection
// matched a tone set on that call (issue #387).
func migrateTalkgroupTranscribeOnToneOnly(db *Database) error {
	if _, err := db.Exec(`ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "transcribeOnToneOnly" boolean NOT NULL DEFAULT false`); err != nil {
		return fmt.Errorf("migrateTalkgroupTranscribeOnToneOnly: %w", err)
	}
	return nil
}

// migrateTalkgroupDuplicateDetectionExclude lets a talkgroup skip duplicate-call
// suppression (single-site channels that never have true duplicates).
func migrateTalkgroupDuplicateDetectionExclude(db *Database) error {
	if _, err := db.Exec(`ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "duplicateDetectionExclude" boolean NOT NULL DEFAULT false`); err != nil {
		return fmt.Errorf("migrateTalkgroupDuplicateDetectionExclude: %w", err)
	}
	return nil
}

// migrateCallsAudioPath records where each call's audio lives when it is kept
// outside the database ("fs:<key>" or "s3:<key>"; empty = calls."audio").
func migrateCallsAudioPath(db *Database) error {
	if _, err := db.Exec(`ALTER TABLE "calls" ADD COLUMN IF NOT EXISTS "audioPath" text NOT NULL DEFAULT ''`); err != nil {
		return fmt.Errorf("migrateCallsAudioPath: %w", err)
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS "idx_calls_audioPath" ON "calls" ("audioPath") WHERE "audioPath" <> ''`); err != nil {
		return fmt.Errorf("migrateCallsAudioPath index: %w", err)
	}
	return nil
}

// migrateTalkgroupAlertEveryCall lets an alerting talkgroup alert on keywords
// instead of every voiced call. Defaults true so existing alerting talkgroups keep
// alerting on every call.
func migrateTalkgroupAlertEveryCall(db *Database) error {
	if _, err := db.Exec(`ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "alertEveryCall" boolean NOT NULL DEFAULT true`); err != nil {
		return fmt.Errorf("migrateTalkgroupAlertEveryCall: %w", err)
	}
	return nil
}

// migrateRequireListenerSignIn seeds the explicit requireListenerSignIn option from
// the previous implicit rules (userRegistrationEnabled OR any user PIN), so existing
// locked scanners stay locked and new installs stay open until the admin toggles it.
func migrateRequireListenerSignIn(db *Database) error {
	var existing sql.NullString
	err := db.Sql.QueryRow(`SELECT "value" FROM "options" WHERE "key" = $1`, "requireListenerSignIn").Scan(&existing)
	if err == nil && existing.Valid {
		return nil // already configured
	}
	if err != nil && err != sql.ErrNoRows {
		return fmt.Errorf("migrateRequireListenerSignIn: lookup: %w", err)
	}

	require := false

	var regVal sql.NullString
	if qerr := db.Sql.QueryRow(`SELECT "value" FROM "options" WHERE "key" = $1`, "userRegistrationEnabled").Scan(&regVal); qerr == nil && regVal.Valid {
		var enabled bool
		if uerr := json.Unmarshal([]byte(regVal.String), &enabled); uerr == nil && enabled {
			require = true
		}
	}

	if !require {
		var pinCount int
		// Any non-empty PIN means the old HasPins() gate would have locked the server.
		qerr := db.Sql.QueryRow(`SELECT COUNT(*) FROM "users" WHERE COALESCE("pin", '') <> ''`).Scan(&pinCount)
		if qerr != nil {
			return fmt.Errorf("migrateRequireListenerSignIn: pin count: %w", qerr)
		}
		if pinCount > 0 {
			require = true
		}
	}

	raw, _ := json.Marshal(require)
	if _, err := db.Exec(`INSERT INTO "options" ("key", "value") VALUES ($1, $2)`, "requireListenerSignIn", string(raw)); err != nil {
		return fmt.Errorf("migrateRequireListenerSignIn: insert: %w", err)
	}
	return nil
}

// migrateUserGroupFeatures adds free-group + per-surface feature flags on userGroups.
// Existing rows keep empty features (= all-on) and isFreeGroup=false.
func migrateUserGroupFeatures(db *Database) error {
	queries := []string{
		`ALTER TABLE "userGroups" ADD COLUMN IF NOT EXISTS "isFreeGroup" boolean NOT NULL DEFAULT false`,
		`ALTER TABLE "userGroups" ADD COLUMN IF NOT EXISTS "features" text NOT NULL DEFAULT ''`,
	}
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			return fmt.Errorf("migrateUserGroupFeatures: %w", err)
		}
	}
	return nil
}

// migrateUserGroupAdFreeExcluded adds the per-group opt-out from server-wide ad-free.
func migrateUserGroupAdFreeExcluded(db *Database) error {
	if _, err := db.Exec(`ALTER TABLE "userGroups" ADD COLUMN IF NOT EXISTS "adFreeExcluded" boolean NOT NULL DEFAULT false`); err != nil {
		return fmt.Errorf("migrateUserGroupAdFreeExcluded: %w", err)
	}
	return nil
}

// migrateUserGroupReplacedByPaid adds the per-group "fallback tier" flag:
// members leave the group while they hold a paid membership and return to it
// when their last paid membership ends.
func migrateUserGroupReplacedByPaid(db *Database) error {
	if _, err := db.Exec(`ALTER TABLE "userGroups" ADD COLUMN IF NOT EXISTS "replacedByPaid" boolean NOT NULL DEFAULT false`); err != nil {
		return fmt.Errorf("migrateUserGroupReplacedByPaid: %w", err)
	}
	return nil
}

// migratePublicApi adds user-scoped public REST API keys, capabilities, usage audit,
// and outbound alert webhook destinations (separate from uploader apikeys).
func migratePublicApi(db *Database) error {
	queries := []string{
		`ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "publicApiEnabled" boolean NOT NULL DEFAULT false`,
		`ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "publicApiCapabilities" text NOT NULL DEFAULT '{}'`,
		`CREATE TABLE IF NOT EXISTS "publicApiKeys" (
			"keyId" bigserial NOT NULL PRIMARY KEY,
			"userId" bigint NOT NULL,
			"name" text NOT NULL DEFAULT '',
			"keyPrefix" text NOT NULL DEFAULT '',
			"keyHash" text NOT NULL DEFAULT '',
			"createdAt" bigint NOT NULL DEFAULT 0,
			"lastUsedAt" bigint NOT NULL DEFAULT 0,
			"disabled" boolean NOT NULL DEFAULT false,
			"requestCount" bigint NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS "publicApiKeys_userId_idx" ON "publicApiKeys" ("userId")`,
		`CREATE UNIQUE INDEX IF NOT EXISTS "publicApiKeys_keyHash_idx" ON "publicApiKeys" ("keyHash")`,
		`CREATE TABLE IF NOT EXISTS "publicApiKeyUsage" (
			"usageId" bigserial NOT NULL PRIMARY KEY,
			"keyId" bigint NOT NULL,
			"path" text NOT NULL DEFAULT '',
			"status" integer NOT NULL DEFAULT 0,
			"at" bigint NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS "publicApiKeyUsage_keyId_at_idx" ON "publicApiKeyUsage" ("keyId", "at" DESC)`,
		`CREATE INDEX IF NOT EXISTS "publicApiKeyUsage_at_idx" ON "publicApiKeyUsage" ("at")`,
		`CREATE TABLE IF NOT EXISTS "publicApiWebhooks" (
			"webhookId" bigserial NOT NULL PRIMARY KEY,
			"userId" bigint NOT NULL,
			"destinationType" text NOT NULL DEFAULT 'custom',
			"url" text NOT NULL DEFAULT '',
			"email" text NOT NULL DEFAULT '',
			"secret" text NOT NULL DEFAULT '',
			"enabled" boolean NOT NULL DEFAULT true,
			"alertTypes" text NOT NULL DEFAULT '["*"]',
			"createdAt" bigint NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS "publicApiWebhooks_userId_idx" ON "publicApiWebhooks" ("userId")`,
	}
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			return fmt.Errorf("migratePublicApi: %w", err)
		}
	}
	return nil
}

// migrateListenerVisits stores who opened the scanner. Signed-in rows keep a
// userId; anonymous rows stay unattached until a later sign-in claims them.
func migrateListenerVisits(db *Database) error {
	queries := []string{
		`CREATE TABLE IF NOT EXISTS "listenerVisits" (
			"visitId" bigserial NOT NULL PRIMARY KEY,
			"userId" bigint NULL,
			"ip" text NOT NULL DEFAULT '',
			"userAgent" text NOT NULL DEFAULT '',
			"origin" text NOT NULL DEFAULT '',
			"referer" text NOT NULL DEFAULT '',
			"acceptLanguage" text NOT NULL DEFAULT '',
			"clientKind" text NOT NULL DEFAULT '',
			"listenLink" text NOT NULL DEFAULT '',
			"how" text NOT NULL DEFAULT '',
			"authNote" text NOT NULL DEFAULT '',
			"detail" text NOT NULL DEFAULT '',
			"hits" integer NOT NULL DEFAULT 1,
			"badPins" integer NOT NULL DEFAULT 0,
			"openedAt" bigint NOT NULL DEFAULT 0,
			"lastSeenAt" bigint NOT NULL DEFAULT 0,
			"closedAt" bigint NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS "listenerVisits_user_seen_idx" ON "listenerVisits" ("userId", "lastSeenAt" DESC)`,
		`CREATE INDEX IF NOT EXISTS "listenerVisits_seen_idx" ON "listenerVisits" ("lastSeenAt" DESC)`,
		`CREATE INDEX IF NOT EXISTS "listenerVisits_ip_idx" ON "listenerVisits" ("ip")`,
	}
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			return fmt.Errorf("migrateListenerVisits: %w", err)
		}
	}
	return nil
}

// migratePublicApiUsageAtIndex adds a standalone "at" index for hourly usage pruning.
// Idempotent for hosts that already got the index from a later migratePublicApi revision.
func migratePublicApiUsageAtIndex(db *Database) error {
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS "publicApiKeyUsage_at_idx" ON "publicApiKeyUsage" ("at")`); err != nil {
		return fmt.Errorf("migratePublicApiUsageAtIndex: %w", err)
	}
	return nil
}
