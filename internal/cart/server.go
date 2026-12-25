// Package cart stores product snapshots in a database owned by Cart.
package cart

import (
	"context"
	_ "embed"
	"strings"

	shop "example.com/order-service/gen/shop/v1"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

//go:embed schema.sql
var schema string

type Server struct {
	shop.UnimplementedCartServer
	db *pgxpool.Pool
}

func New(ctx context.Context, db *pgxpool.Pool) (*Server, error) {
	if _, err := db.Exec(ctx, schema); err != nil {
		return nil, err
	}
	return &Server{db: db}, nil
}

type queryer interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func snapshot(ctx context.Context, db queryer, owner string) (*shop.CartSnapshot, error) {
	if strings.TrimSpace(owner) == "" {
		return nil, status.Error(codes.InvalidArgument, "owner required")
	}
	rows, err := db.Query(ctx, `SELECT product_id,name,price,quantity FROM cart_items
 WHERE owner_id=$1 ORDER BY product_id`, owner)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*shop.CartLine, error) {
		item := &shop.CartLine{Product: &shop.Product{}}
		err := row.Scan(&item.Product.Id, &item.Product.Name, &item.Product.Price, &item.Quantity)
		return item, err
	})
	if err != nil {
		return nil, err
	}
	return &shop.CartSnapshot{Items: items}, nil
}

func (s *Server) GetCart(ctx context.Context, in *shop.GetCartRequest) (*shop.CartSnapshot, error) {
	return snapshot(ctx, s.db, in.GetOwner())
}

func (s *Server) SetItem(ctx context.Context, in *shop.SetItemRequest) (*shop.CartSnapshot, error) {
	p := in.GetProduct()
	if strings.TrimSpace(in.GetOwner()) == "" || p.GetId() <= 0 || strings.TrimSpace(p.GetName()) == "" || p.GetPrice() <= 0 || in.GetQuantity() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "invalid cart item")
	}
	var result *shop.CartSnapshot
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO cart_items(owner_id,product_id,name,price,quantity)
  VALUES ($1,$2,$3,$4,$5)
  ON CONFLICT(owner_id,product_id) DO UPDATE
  SET name=excluded.name, price=excluded.price,quantity=excluded.quantity`, in.Owner, p.Id, p.Name, p.Price, in.Quantity)
		if err != nil {
			return err
		}
		result, err = snapshot(ctx, tx, in.Owner)
		return err
	})
	return result, err
}

func (s *Server) ClearCart(ctx context.Context, in *shop.ClearCartRequest) (*shop.CartSnapshot, error) {
	if strings.TrimSpace(in.GetOwner()) == "" {
		return nil, status.Error(codes.InvalidArgument, "owner required")
	}
	if _, err := s.db.Exec(ctx, "DELETE FROM cart_items WHERE owner_id=$1", in.Owner); err != nil {
		return nil, err
	}
	return &shop.CartSnapshot{}, nil
}
