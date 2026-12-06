package market

import (
	"context"
	"fmt"
)

// Free live data only exists for US exchanges, so Canadian companies are
// traded through their US (New York) listings, priced in US dollars.
// This maps Toronto tickers to the same company's US ticker.
var usListing = map[string]string{
	"SHOP.TO": "SHOP", // Shopify
	"RY.TO":   "RY",   // Royal Bank of Canada
	"TD.TO":   "TD",   // Toronto-Dominion Bank
	"BMO.TO":  "BMO",  // Bank of Montreal
	"BNS.TO":  "BNS",  // Scotiabank
	"CM.TO":   "CM",   // CIBC
	"ENB.TO":  "ENB",  // Enbridge
	"TRP.TO":  "TRP",  // TC Energy
	"CNQ.TO":  "CNQ",  // Canadian Natural Resources
	"SU.TO":   "SU",   // Suncor
	"CNR.TO":  "CNI",  // CN Rail (different ticker in New York)
	"CP.TO":   "CP",   // CPKC
	"BN.TO":   "BN",   // Brookfield
	"MFC.TO":  "MFC",  // Manulife
	"SLF.TO":  "SLF",  // Sun Life
	"NTR.TO":  "NTR",  // Nutrien
	"BCE.TO":  "BCE",  // BCE
	"T.TO":    "TU",   // Telus (different ticker in New York)
}

// CanadianError explains why a Toronto ticker has no live price, and which
// US ticker to use instead (if the company has one).
type CanadianError struct {
	Symbol   string
	USSymbol string // "" if there's no US listing
}

func (e *CanadianError) Error() string {
	if e.USSymbol != "" {
		return fmt.Sprintf("live prices for %s aren't available; the same company trades in New York as %s (in USD)", e.Symbol, e.USSymbol)
	}
	return fmt.Sprintf("live prices for Canadian-only listings like %s aren't available yet", e.Symbol)
}

// canadaGuard wraps any provider: Canadian tickers get a helpful error
// instead of being sent to a source that can't price them.
type canadaGuard struct{ Provider }

func (g canadaGuard) Quote(ctx context.Context, symbol string) (Quote, error) {
	if IsCanadian(symbol) {
		return Quote{}, &CanadianError{symbol, usListing[symbol]}
	}
	return g.Provider.Quote(ctx, symbol)
}

func (g canadaGuard) Bars(ctx context.Context, symbol string, r Range) ([]Bar, error) {
	if IsCanadian(symbol) {
		return nil, &CanadianError{symbol, usListing[symbol]}
	}
	return g.Provider.Bars(ctx, symbol, r)
}

// Search: typing a Toronto ticker like "shop.to" finds the US listing.
func (g canadaGuard) Search(ctx context.Context, query string) ([]Asset, error) {
	if sym, err := NormalizeSymbol(query); err == nil {
		if us, ok := usListing[sym]; ok {
			query = us
		}
	}
	return g.Provider.Search(ctx, query)
}

// New picks the data source: live Alpaca data when keys are set, otherwise
// the simulator (local development, tests, CI). Either way, Canadian tickers
// are guided to their US listings.
func New(alpacaKeyID, alpacaSecret string) Provider {
	if alpacaKeyID != "" && alpacaSecret != "" {
		return canadaGuard{NewAlpaca(alpacaKeyID, alpacaSecret)}
	}
	return canadaGuard{NewSimulated()}
}
