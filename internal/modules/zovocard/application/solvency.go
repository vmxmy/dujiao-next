package application

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"

	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"
)

// assess 读取可用余额与套餐兑换价，按配置汇率算出偿付结论。
func (s *Service) assess(ctx context.Context, creds zovocardcontract.Credentials, rate zovocarddomain.CheckoutRate, stock map[string]zovocarddomain.PlanStock) (zovocarddomain.Solvency, error) {
	queryCtx, cancel := context.WithTimeout(ctx, providerQueryTimeout)
	defer cancel()
	balance, err := s.provider.GetBalance(queryCtx, creds)
	if err != nil {
		return zovocarddomain.Solvency{}, wrapQueryError(err)
	}
	spendable, err := parseUMinor(balance.SpendableBalance)
	if err != nil {
		return zovocarddomain.Solvency{}, err
	}
	catalog, err := s.provider.ListPlans(queryCtx, creds)
	if err != nil {
		return zovocarddomain.Solvency{}, wrapQueryError(err)
	}
	prices := make(map[string]zovocarddomain.CheckoutPrice, len(catalog.Plans))
	for _, plan := range catalog.Plans {
		prices[plan.Key] = zovocarddomain.CheckoutPrice{Currency: plan.CheckoutCurrency, AmountMinor: plan.CheckoutAmountMinor}
	}
	return zovocarddomain.AssessSolvency(stock, prices, rate, spendable), nil
}

// parseUMinor 把卡台返回的 U 小数金额按精确十进制折成 U 分，向下取整（可用余额宁低勿高）。
func parseUMinor(value string) (zovocarddomain.UMinor, error) {
	rat, ok := new(big.Rat).SetString(strings.TrimSpace(value))
	if !ok {
		return 0, fmt.Errorf("invalid spendable balance %q", value)
	}
	cents := new(big.Int).Mul(rat.Num(), big.NewInt(100))
	cents.Div(cents, rat.Denom())
	if !cents.IsInt64() {
		return 0, errors.New("spendable balance out of range")
	}
	return zovocarddomain.UMinor(cents.Int64()), nil
}
