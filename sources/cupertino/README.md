# City of Cupertino

Cupertino publishes its meetings on Legistar: <https://cupertino.legistar.com/Calendar.aspx>.
The subdomain is the Legistar client name, which is the only setting `legistar` needs.

`legistar` is a native kind: the host's built-in connector reads the Legistar Web API, so this
source has no parser and no fixtures. `make verify` checks its settings and cannot replay it.
The API answers for this client at `https://webapi.legistar.com/v1/cupertino/events`.

Covered: every body the API returns for this client.
