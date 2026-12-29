-- Rule condition JSON gains query expressions. Legacy structured conditions
-- retain their semantics. Old binaries must refuse this schema, as they would
-- otherwise ignore expressions (including target guards).
PRAGMA user_version=14;
