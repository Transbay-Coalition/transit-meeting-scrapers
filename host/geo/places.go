package geo

// counties is the reference geography: the nine Bay Area counties and their
// incorporated cities. It is the single definition: jurisdiction slugs are
// validated against it and a host seeds its stored places from it, so there is
// no second copy to drift.
//
// Compiled from 2020 census populations, with city membership verified against
// MTC's and the county LAFCos' own counts. Cities are listed in descending
// order of population; nothing depends on that order beyond making a diff
// readable.
//
// Six slugs name both a county and a city — alameda, napa, san-francisco,
// san-mateo, santa-clara, sonoma. Every lookup keys on (kind, slug); see geo.go.
//
// Sixteen of the 101 are legally incorporated as towns rather than cities
// (Danville, Moraga, Corte Madera, Fairfax, Ross, San Anselmo, Tiburon,
// Yountville, Atherton, Colma, Hillsborough, Portola Valley, Woodside, Los
// Altos Hills, Los Gatos, Windsor). The distinction is nominal under the Gov.
// Code and carries no meaning here, so Kind is City for all of them.
var counties = []county{
	{slug: "alameda", name: "Alameda County", cities: []city{
		{slug: "oakland", name: "Oakland"},
		{slug: "fremont", name: "Fremont"},
		{slug: "hayward", name: "Hayward"},
		{slug: "berkeley", name: "Berkeley"},
		{slug: "san-leandro", name: "San Leandro"},
		{slug: "livermore", name: "Livermore"},
		{slug: "pleasanton", name: "Pleasanton"},
		{slug: "alameda", name: "Alameda"},
		{slug: "dublin", name: "Dublin"},
		{slug: "union-city", name: "Union City"},
		{slug: "newark", name: "Newark"},
		{slug: "albany", name: "Albany"},
		{slug: "emeryville", name: "Emeryville"},
		{slug: "piedmont", name: "Piedmont"},
	}},
	{slug: "contra-costa", name: "Contra Costa County", cities: []city{
		{slug: "concord", name: "Concord"},
		{slug: "richmond", name: "Richmond"},
		{slug: "antioch", name: "Antioch"},
		{slug: "san-ramon", name: "San Ramon"},
		{slug: "pittsburg", name: "Pittsburg"},
		{slug: "walnut-creek", name: "Walnut Creek"},
		{slug: "brentwood", name: "Brentwood"},
		{slug: "danville", name: "Danville"},
		{slug: "oakley", name: "Oakley"},
		{slug: "martinez", name: "Martinez"},
		{slug: "pleasant-hill", name: "Pleasant Hill"},
		{slug: "san-pablo", name: "San Pablo"},
		{slug: "hercules", name: "Hercules"},
		{slug: "el-cerrito", name: "El Cerrito"},
		{slug: "lafayette", name: "Lafayette"},
		{slug: "orinda", name: "Orinda"},
		{slug: "pinole", name: "Pinole"},
		{slug: "moraga", name: "Moraga"},
		{slug: "clayton", name: "Clayton"},
	}},
	{slug: "marin", name: "Marin County", cities: []city{
		{slug: "san-rafael", name: "San Rafael"},
		{slug: "novato", name: "Novato"},
		{slug: "mill-valley", name: "Mill Valley"},
		{slug: "larkspur", name: "Larkspur"},
		{slug: "san-anselmo", name: "San Anselmo"},
		{slug: "corte-madera", name: "Corte Madera"},
		{slug: "tiburon", name: "Tiburon"},
		{slug: "fairfax", name: "Fairfax"},
		{slug: "sausalito", name: "Sausalito"},
		{slug: "ross", name: "Ross"},
		{slug: "belvedere", name: "Belvedere"},
	}},
	{slug: "napa", name: "Napa County", cities: []city{
		{slug: "napa", name: "Napa"},
		{slug: "american-canyon", name: "American Canyon"},
		{slug: "st-helena", name: "St. Helena"},
		{slug: "calistoga", name: "Calistoga"},
		{slug: "yountville", name: "Yountville"},
	}},
	{slug: "san-francisco", name: "San Francisco County", cities: []city{
		{slug: "san-francisco", name: "San Francisco"},
	}},
	{slug: "san-mateo", name: "San Mateo County", cities: []city{
		{slug: "san-mateo", name: "San Mateo"},
		{slug: "daly-city", name: "Daly City"},
		{slug: "redwood-city", name: "Redwood City"},
		{slug: "south-san-francisco", name: "South San Francisco"},
		{slug: "san-bruno", name: "San Bruno"},
		{slug: "foster-city", name: "Foster City"},
		{slug: "menlo-park", name: "Menlo Park"},
		{slug: "pacifica", name: "Pacifica"},
		{slug: "burlingame", name: "Burlingame"},
		{slug: "san-carlos", name: "San Carlos"},
		{slug: "east-palo-alto", name: "East Palo Alto"},
		{slug: "belmont", name: "Belmont"},
		{slug: "millbrae", name: "Millbrae"},
		{slug: "half-moon-bay", name: "Half Moon Bay"},
		{slug: "hillsborough", name: "Hillsborough"},
		{slug: "atherton", name: "Atherton"},
		{slug: "woodside", name: "Woodside"},
		{slug: "brisbane", name: "Brisbane"},
		{slug: "portola-valley", name: "Portola Valley"},
		{slug: "colma", name: "Colma"},
	}},
	{slug: "santa-clara", name: "Santa Clara County", cities: []city{
		{slug: "san-jose", name: "San Jose"},
		{slug: "sunnyvale", name: "Sunnyvale"},
		{slug: "santa-clara", name: "Santa Clara"},
		{slug: "mountain-view", name: "Mountain View"},
		{slug: "milpitas", name: "Milpitas"},
		{slug: "palo-alto", name: "Palo Alto"},
		{slug: "cupertino", name: "Cupertino"},
		{slug: "gilroy", name: "Gilroy"},
		{slug: "morgan-hill", name: "Morgan Hill"},
		{slug: "campbell", name: "Campbell"},
		{slug: "los-gatos", name: "Los Gatos"},
		{slug: "los-altos", name: "Los Altos"},
		{slug: "saratoga", name: "Saratoga"},
		{slug: "los-altos-hills", name: "Los Altos Hills"},
		{slug: "monte-sereno", name: "Monte Sereno"},
	}},
	{slug: "solano", name: "Solano County", cities: []city{
		{slug: "vallejo", name: "Vallejo"},
		{slug: "fairfield", name: "Fairfield"},
		{slug: "vacaville", name: "Vacaville"},
		{slug: "suisun-city", name: "Suisun City"},
		{slug: "benicia", name: "Benicia"},
		{slug: "dixon", name: "Dixon"},
		{slug: "rio-vista", name: "Rio Vista"},
	}},
	{slug: "sonoma", name: "Sonoma County", cities: []city{
		{slug: "santa-rosa", name: "Santa Rosa"},
		{slug: "petaluma", name: "Petaluma"},
		{slug: "rohnert-park", name: "Rohnert Park"},
		{slug: "windsor", name: "Windsor"},
		{slug: "healdsburg", name: "Healdsburg"},
		{slug: "sonoma", name: "Sonoma"},
		{slug: "cloverdale", name: "Cloverdale"},
		{slug: "sebastopol", name: "Sebastopol"},
		{slug: "cotati", name: "Cotati"},
	}},
}
