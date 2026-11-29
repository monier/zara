# queries

SQL queries compiled by `sqlc` into `internal/db` (`make db-build`). One file per business subject.
Every value is a bound parameter; a sort column or other non-parameterisable fragment is chosen
from a code-defined allow-list, never concatenated from input.
