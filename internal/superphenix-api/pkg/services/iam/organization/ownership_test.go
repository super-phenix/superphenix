package organization_test

import (
	"context"
	"errors"
	"maps"
	"regexp"
	"testing"

	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db"
	crud "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/crud/organization"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/model"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/iam/organization"
	"github.com/super-phenix/superphenix/pkg/permify-wrapper/pkg/client"

	"buf.build/gen/go/permifyco/permify/grpc/go/base/v1/basev1grpc"
	permify "buf.build/gen/go/permifyco/permify/protocolbuffers/go/base/v1"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// fakePermify keeps the groups of each user. Its write number failOn fails, and every one from it when down is set.
type fakePermify struct {
	basev1grpc.DataClient
	groups map[string][]string
	writes int
	failOn int
	down   bool
}

func (f *fakePermify) DeleteRelationships(_ context.Context, r *permify.RelationshipDeleteRequest, _ ...grpc.CallOption) (*permify.RelationshipDeleteResponse, error) {
	for _, user := range r.Filter.Subject.Ids {
		delete(f.groups, user)
	}
	return &permify.RelationshipDeleteResponse{}, nil
}

func (f *fakePermify) WriteRelationships(ctx context.Context, r *permify.RelationshipWriteRequest, _ ...grpc.CallOption) (*permify.RelationshipWriteResponse, error) {
	f.writes++
	if f.writes == f.failOn || (f.down && f.writes > f.failOn) {
		return nil, errors.New("permify unavailable")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, t := range r.Tuples {
		f.groups[t.Subject.Id] = append(f.groups[t.Subject.Id], t.Entity.Id)
	}
	return &permify.RelationshipWriteResponse{}, nil
}

func setupMockDB(t *testing.T) sqlmock.Sqlmock {
	t.Helper()
	sqlDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	gormDB, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{})
	require.NoError(t, err)
	oldClient := db.Client
	db.Client = gormDB
	t.Cleanup(func() {
		assert.NoError(t, mock.ExpectationsWereMet())
		db.Client = oldClient
		_ = sqlDB.Close()
	})
	return mock
}

// Whatever fails, Permify ends with the groups of the owner the database names.
func TestTransferOwnership(t *testing.T) {
	orgaId, ownerGroup, admin, guest := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	oldOwner, newOwner := uuid.New(), uuid.New()
	before := map[string][]string{oldOwner.String(): {ownerGroup.String()}, newOwner.String(): {guest.String()}}
	boom := errors.New("boom")

	tests := []struct {
		name           string
		oldOwnerGroups []uuid.UUID
		clientGone     bool
		ownerChanged   bool
		updateErr      error
		commitErr      error
		// committed is set when the commit succeeded although it reported commitErr.
		committed     bool
		permifyFailOn int
		permifyDown   bool
		wantErr       string
		wantErrIs     error
		wantRestore   bool
		wantPermify   map[string][]string
	}{
		{name: "old owner leaves", wantPermify: map[string][]string{newOwner.String(): {ownerGroup.String()}}},
		{name: "old owner stays in groups", oldOwnerGroups: []uuid.UUID{admin, guest}, wantPermify: map[string][]string{
			newOwner.String(): {ownerGroup.String()}, oldOwner.String(): {admin.String(), guest.String()}}},
		{name: "client gone", clientGone: true, wantPermify: map[string][]string{newOwner.String(): {ownerGroup.String()}}},
		{name: "transferred meanwhile", ownerChanged: true, wantErrIs: organization.ErrOwnerChanged, wantPermify: before},
		{name: "database write fails", updateErr: boom, wantErrIs: boom, wantPermify: before},
		{name: "new owner not granted", permifyFailOn: 1, wantErr: "to the new owner", wantRestore: true, wantPermify: before},
		{name: "old owner not updated", oldOwnerGroups: []uuid.UUID{admin}, permifyFailOn: 2, wantErr: "groups of the old owner",
			wantRestore: true, wantPermify: before},
		{name: "commit fails", commitErr: boom, wantErrIs: boom, wantRestore: true, wantPermify: before},
		{name: "commit succeeds but reports an error", oldOwnerGroups: []uuid.UUID{admin}, commitErr: boom, committed: true,
			wantErrIs: boom, wantRestore: true, wantPermify: map[string][]string{
				newOwner.String(): {ownerGroup.String()}, oldOwner.String(): {admin.String()}}},
		{name: "restore fails too", permifyFailOn: 1, permifyDown: true, wantErr: "permify may still hold", wantRestore: true,
			wantPermify: map[string][]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakePermify{groups: maps.Clone(before), failOn: tt.permifyFailOn, down: tt.permifyDown}
			require.NoError(t, client.InitPermify("localhost:0"))
			client.Data = fake

			mock := setupMockDB(t)
			mock.ExpectQuery(`SELECT .* FROM "groups"`).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(ownerGroup))
			mock.ExpectBegin()
			locked := sqlmock.NewRows([]string{"id", "owner_id"})
			if !tt.ownerChanged {
				locked.AddRow(orgaId, oldOwner)
			}
			mock.ExpectQuery(`SELECT .* FROM "organizations" .*`+regexp.QuoteMeta("owner_id = $2")+`.* FOR UPDATE`).
				WithArgs(orgaId, oldOwner, 1).WillReturnRows(locked)
			if !tt.ownerChanged {
				update := mock.ExpectExec(`UPDATE "organizations" SET "owner_id"`)
				if tt.updateErr != nil {
					update.WillReturnError(tt.updateErr)
				} else {
					update.WillReturnResult(sqlmock.NewResult(0, 1))
					mock.ExpectExec(`DELETE FROM "user_organizations"`).WithArgs(orgaId, newOwner, oldOwner).
						WillReturnResult(sqlmock.NewResult(0, 2))
					if len(tt.oldOwnerGroups) > 0 {
						mock.ExpectExec(`INSERT INTO "user_organizations"`).WillReturnResult(sqlmock.NewResult(0, 1))
					}
				}
			}
			switch {
			case tt.commitErr != nil:
				mock.ExpectCommit().WillReturnError(tt.commitErr)
			case tt.wantErr != "" || tt.wantErrIs != nil:
				mock.ExpectRollback()
			default:
				mock.ExpectCommit()
			}
			if tt.wantRestore {
				owner, member, memberGroup := oldOwner, newOwner, guest
				if tt.committed {
					owner, member, memberGroup = newOwner, oldOwner, admin
				}
				mock.ExpectBegin()
				mock.ExpectQuery(`SELECT .* FROM "organizations" .* FOR UPDATE`).
					WillReturnRows(sqlmock.NewRows([]string{"id", "owner_id"}).AddRow(orgaId, owner))
				mock.ExpectQuery(`SELECT "group_id" FROM "user_organizations"`).WithArgs(orgaId, member).
					WillReturnRows(sqlmock.NewRows([]string{"group_id"}).AddRow(memberGroup.String()))
				if tt.permifyDown {
					mock.ExpectRollback()
				} else {
					mock.ExpectCommit()
				}
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.clientGone {
				cancel()
			}
			err := organization.TransferOwnership(ctx, orgaId, oldOwner, newOwner, tt.oldOwnerGroups)
			if tt.wantErrIs != nil {
				require.ErrorIs(t, err, tt.wantErrIs)
			} else if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantPermify, fake.groups)
		})
	}
}

// An edit of the organization must not write back the owner it read.
func TestUpdateInfoKeepsTheOwner(t *testing.T) {
	contact := "billing@example.com"
	tests := []struct {
		name string
		orga model.Organization
	}{
		{name: "name and contact", orga: model.Organization{Name: "Acme", BillingContact: &contact}},
		{name: "contacts cleared", orga: model.Organization{Name: "Acme"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.orga.ID, tt.orga.OwnerId = uuid.New(), uuid.New()
			mock := setupMockDB(t)
			mock.ExpectBegin()
			mock.ExpectExec(`^UPDATE "organizations" SET "updated_at"=\$1,"name"=\$2,"administrative_contact"=\$3,"billing_contact"=\$4,"technical_contact"=\$5 WHERE`).
				WithArgs(sqlmock.AnyArg(), tt.orga.Name, nil, tt.orga.BillingContact, nil, tt.orga.ID).
				WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
			require.NoError(t, crud.UpdateInfo(context.Background(), &tt.orga))
		})
	}
}
