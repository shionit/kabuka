package kabuka

import (
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"golang.org/x/xerrors"

	"github.com/PuerkitoBio/goquery"
	"github.com/gocarina/gocsv"
	"github.com/goccy/go-json"
	"github.com/shionit/kabuka/v2/internal/app/kabuka/fetcher"
	"github.com/shionit/kabuka/v2/internal/app/kabuka/model"
)

const (
	financeSiteUrl = "https://finance.yahoo.co.jp/search/?query="
)

func (k *Kabuka) Execute() error {
	result, err := k.fetch()
	if err != nil {
		return err
	}
	output, err := k.formatOutput(result)
	if err != nil {
		return err
	}
	fmt.Println(output)
	return nil
}

// fetch stock information from finance website.
func (k *Kabuka) fetch() (*model.Stock, error) {
	client := k.httpClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	baseURL := k.baseURL
	if baseURL == "" {
		baseURL = financeSiteUrl
	}
	// Yahoo! Finance Web scraping
	res, err := client.Get(baseURL + k.Symbol)
	if err != nil {
		return nil, xerrors.Errorf("Http client Get failed, err: %w", err)
	}
	defer func() {
		if err := res.Body.Close(); err != nil {
			log.Printf("failed to close response body: %v\n", err)
		}
	}()
	if res.StatusCode != http.StatusOK {
		return nil, xerrors.Errorf("Http client Get status code error: %d %s, err: %w",
			res.StatusCode, res.Status, err)
	}

	// Check if we're on a search results page (multiple results)
	if isSearchResultsPage(res, baseURL) {
		// Try to find and follow the correct product link
		quoteBaseURL := k.quoteBaseURL
		if quoteBaseURL == "" {
			quoteBaseURL = "https://finance.yahoo.co.jp/quote/"
		}
		productURL, err := findProductLinkFromSearchResults(res, k.Symbol, quoteBaseURL)
		if err != nil {
			return nil, xerrors.New("Symbol is not found.")
		}

		// Follow the product link to get the actual stock page
		productRes, err := client.Get(productURL)
		if err != nil {
			return nil, xerrors.Errorf("Failed to fetch product page, err: %w", err)
		}
		defer func() {
			if err := productRes.Body.Close(); err != nil {
				log.Printf("failed to close product response body: %v\n", err)
			}
		}()

		if productRes.StatusCode != http.StatusOK {
			return nil, xerrors.Errorf("Product page status code error: %d %s", productRes.StatusCode, productRes.Status)
		}

		// Use the product response for further processing
		res = productRes
	}

	doc, err := goquery.NewDocumentFromReader(res.Body)
	if err != nil {
		return nil, xerrors.Errorf("goquery NewDocument failed, err: %w", err)
	}

	f := fetcher.SelectFetcher(doc)
	if f == nil {
		return nil, xerrors.New("Unknown market type.")
	}

	paths := strings.Split(res.Request.URL.Path, "/")
	symbol := paths[len(paths)-1]
	symbol = SanitizeInput(symbol)
	return f.Fetch(doc, symbol, k.ShowDetail)
}

// isSearchResultsPage checks if the response is a search results page (multiple results)
func isSearchResultsPage(res *http.Response, baseURL string) bool {
	url := res.Request.URL.String()
	// If location is back to search page, we have multiple results
	return strings.HasPrefix(url, baseURL)
}

// findProductLinkFromSearchResults extracts the correct product link from search results
func findProductLinkFromSearchResults(res *http.Response, symbol string, expectedPrefix string) (string, error) {
	doc, err := goquery.NewDocumentFromReader(res.Body)
	if err != nil {
		return "", xerrors.Errorf("Failed to parse search results page, err: %w", err)
	}

	var productURL string

	doc.Find("a").Each(func(index int, item *goquery.Selection) {
		href, exists := item.Attr("href")
		if !exists {
			return
		}

		// Yahoo! Finance renders relative hrefs (e.g. "/quote/3994.T"),
		// so resolve them against the search page URL before comparing.
		// The exact match against expectedPrefix+symbol keeps the
		// followed URL pinned to the expected scheme and host.
		resolved, err := res.Request.URL.Parse(href)
		if err != nil {
			return
		}
		if resolved.String() == expectedPrefix+symbol {
			productURL = resolved.String()
			return
		}
	})

	if productURL == "" {
		return "", xerrors.New("No matching product link found in search results")
	}

	return productURL, nil
}

type stockSummary struct {
	Symbol       string `csv:"symbol"`
	CurrentPrice string `csv:"current_price"`
}

// formatOutput format output string.
func (k *Kabuka) formatOutput(stock *model.Stock) (string, error) {
	var result string

	switch k.Format {
	case OutputFormatTypeText:
		if k.ShowDetail {
			result = fmt.Sprintf("%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s",
				stock.Symbol, stock.CurrentPrice, stock.Change, stock.ChangePct,
				stock.Open, stock.High, stock.Low, stock.Volume)
		} else {
			result = fmt.Sprintf("%s\t%s", stock.Symbol, stock.CurrentPrice)
		}
	case OutputFormatTypeJson:
		b, err := json.Marshal(stock)
		if err != nil {
			return "", xerrors.Errorf("json Marshal failed, err: %w", err)
		}
		result = string(b)
	case OutputFormatTypeCsv:
		var rows any = []*model.Stock{stock}
		if !k.ShowDetail {
			rows = []stockSummary{{Symbol: stock.Symbol, CurrentPrice: stock.CurrentPrice}}
		}
		csvContent, err := gocsv.MarshalString(rows)
		if err != nil {
			return "", xerrors.Errorf("csv Marshal failed, err: %w", err)
		}
		result = csvContent
	default:
		return "", xerrors.New("Unknown formatOutput format.")
	}
	return result, nil
}
