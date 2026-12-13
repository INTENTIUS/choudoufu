output "routes" {
  value = [for key in keys(local.routes) : "qfl-${key}"]
}
