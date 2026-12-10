# Authoritatively manage every grant on the "orders" table: app_reader gets
# SELECT, app_writer gets SELECT/INSERT/UPDATE, and any other grant on the
# table - including column-level grants and grants made outside Terraform -
# is revoked. The keys are in parentheses so they reference the spanner_role
# resources, which also makes Terraform create the roles first.
resource "spanner_table_grants" "orders" {
  table = "orders"

  grants = {
    (spanner_role.app_reader.name) = ["SELECT"]
    (spanner_role.app_writer.name) = ["SELECT", "INSERT", "UPDATE"]
  }
}

# A table in a named schema.
resource "spanner_table_grants" "sales_invoices" {
  schema = "sales"
  table  = "invoices"

  grants = {
    (spanner_role.app_reader.name) = ["SELECT"]
  }
}

# Grants for many tables from one variable, e.g.
# { orders = { app_reader = ["SELECT"] }, invoices = { ... } }.
variable "grants_by_table" {
  type = map(map(set(string)))
}

resource "spanner_table_grants" "this" {
  for_each = var.grants_by_table

  table  = each.key
  grants = each.value
}
